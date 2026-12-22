package bazel_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/lock"
)

func project(t *testing.T, module, rcText string) string {
	t.Helper()

	dir := t.TempDir()

	if module != "" {
		put(t, dir, "MODULE.bazel", module)
	}

	if rcText != "" {
		put(t, dir, ".bazelrc", rcText)
	}

	return dir
}

func dep(version string) string {
	return "bazel_dep(name = \"rtly_acme_widgets\", version = \"" + version + "\")\n"
}

func put(t *testing.T, dir, name, text string) {
	t.Helper()

	err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600)
	if err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, dir, name string) string {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // a test folder
	if err != nil {
		t.Fatal(err)
	}

	return string(raw)
}

const module = "module(name = \"app\", version = \"1.0\")\nbazel_dep(name = \"rattle\", version = \"2.0\")\n"

func TestIsProject(t *testing.T) {
	t.Parallel()

	if bazel.IsProject(project(t, "", "")) || !bazel.IsProject(project(t, module, "")) {
		t.Fatal("wrong detection")
	}
}

func TestModuleName(t *testing.T) {
	t.Parallel()

	if got := bazel.ModuleName("acme/widgets"); got != "rtly_acme_widgets" {
		t.Fatal(got)
	}
}

func TestAddWritesDepAndRegistries(t *testing.T) {
	t.Parallel()

	dir := project(t, module, "build --jobs=4\n")

	err := bazel.Add(dir, "acme/widgets", "1.2.0")
	if err != nil {
		t.Fatal(err)
	}

	wantModule := module + "bazel_dep(name = \"rtly_acme_widgets\", version = \"1.2.0\")\n"
	if got := read(t, dir, "MODULE.bazel"); got != wantModule {
		t.Fatalf("module %q", got)
	}

	want := "build --jobs=4\ncommon --registry=https://rattlery.dev/bcr\ncommon --registry=https://bcr.bazel.build\n"
	if got := read(t, dir, ".bazelrc"); got != want {
		t.Fatalf("rc %q", got)
	}
}

func TestAddIsIdempotentAndUpdates(t *testing.T) {
	t.Parallel()

	dir := project(t, module, "")

	for _, version := range []string{"1.0.0", "1.0.0", "1.1.0"} {
		err := bazel.Add(dir, "acme/widgets", version)
		if err != nil {
			t.Fatal(err)
		}
	}

	got := read(t, dir, "MODULE.bazel")

	once := strings.Count(got, "rtly_acme_widgets") == 1
	if !once || !strings.Contains(got, "1.1.0") || !strings.HasPrefix(got, module) {
		t.Fatalf("module %q", got)
	}

	if strings.Count(read(t, dir, ".bazelrc"), "--registry") != 2 {
		t.Fatalf("rc %q", read(t, dir, ".bazelrc"))
	}
}

func TestAddKeepsMultilineAttributes(t *testing.T) {
	t.Parallel()

	multi := "bazel_dep(\n    name = \"rtly_acme_widgets\",\n    version = \"1.0.0\",\n    dev_dependency = True,\n)\n"
	dir := project(t, multi, "")

	err := bazel.Add(dir, "acme/widgets", "2.0.0")
	if err != nil {
		t.Fatal(err)
	}

	want := "bazel_dep(\n    name = \"rtly_acme_widgets\",\n    version = \"2.0.0\",\n    dev_dependency = True,\n)\n"
	if got := read(t, dir, "MODULE.bazel"); got != want {
		t.Fatalf("module %q", got)
	}
}

func TestRemoveUndoesAdd(t *testing.T) {
	t.Parallel()

	dir := project(t, module, "build --jobs=4\n")

	err := bazel.Add(dir, "acme/widgets", "1.2.0")
	if err != nil {
		t.Fatal(err)
	}

	err = bazel.Remove(dir, "acme/widgets")
	if err != nil {
		t.Fatal(err)
	}

	rcText := read(t, dir, ".bazelrc")
	if read(t, dir, "MODULE.bazel") != module || !strings.Contains(rcText, "--registry") {
		t.Fatal("a package removal must keep the registries while others remain")
	}

	err = bazel.Remove(dir, "acme/widgets")
	if err != nil {
		t.Fatal(err)
	}

	err = bazel.DropRegistries(dir)
	if err != nil {
		t.Fatal(err)
	}

	if read(t, dir, ".bazelrc") != "build --jobs=4\ncommon --registry=https://bcr.bazel.build\n" {
		t.Fatalf("rc %q", read(t, dir, ".bazelrc"))
	}
}

func TestCheck(t *testing.T) {
	t.Parallel()

	pkg := lock.Package{
		Name: "acme/widgets", Version: "1.2.0", SHA256: "x", Publisher: "", Index: 0, Direct: false,
	}
	file := lock.File{Packages: []lock.Package{pkg}}
	dir := project(t, module, "")

	err := bazel.Check(dir, file)
	if !errors.Is(err, bazel.ErrPins) {
		t.Fatalf("missing dep: %v", err)
	}

	put(t, dir, "MODULE.bazel", module+dep("1.1.0"))

	err = bazel.Check(dir, file)
	if !errors.Is(err, bazel.ErrPins) {
		t.Fatalf("wrong pin: %v", err)
	}

	put(t, dir, "MODULE.bazel", module+dep("1.2.0"))

	err = bazel.Check(dir, file)
	if err != nil {
		t.Fatal(err)
	}

	err = bazel.Check(t.TempDir(), file)
	if err != nil {
		t.Fatalf("no MODULE.bazel is not a Bazel project: %v", err)
	}
}

func TestCheckCoversDirectDependenciesOnly(t *testing.T) {
	t.Parallel()

	file := lock.File{Packages: []lock.Package{
		{
			Name:      "acme/widgets",
			Version:   "1.2.0",
			SHA256:    "x",
			Publisher: "",
			Index:     0,
			Direct:    true,
		},
		{Name: "acme/leaf", Version: "0.1.0", SHA256: "y", Publisher: "", Index: 1, Direct: false},
	}}
	dir := project(t, module+dep("1.2.0"), "")

	err := bazel.Check(dir, file)
	if err != nil {
		t.Fatal(err)
	}
}

func TestAddIgnoresACommentedDep(t *testing.T) {
	t.Parallel()

	comment := "# " + dep("1.2.0")
	dir := project(t, comment, "")

	err := bazel.Add(dir, "acme/widgets", "1.3.0")
	if err != nil {
		t.Fatal(err)
	}

	if got := read(t, dir, "MODULE.bazel"); got != comment+dep("1.3.0") {
		t.Fatalf("module %q", got)
	}

	put(t, dir, "MODULE.bazel", comment)

	err = bazel.Check(dir, lock.File{Packages: []lock.Package{{
		Name: "acme/widgets", Version: "1.2.0", SHA256: "x", Publisher: "", Index: 0, Direct: true,
	}}})
	if !errors.Is(err, bazel.ErrPins) {
		t.Fatalf("a comment is not a pin: %v", err)
	}
}
