package bazel_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

func hostileProject(t *testing.T, bazelrc string) string {
	t.Helper()

	top := t.TempDir()
	dir := filepath.Join(top, "p")
	outside := filepath.Join(top, "precious")

	for _, folder := range []string{filepath.Join(dir, ".rtly"), filepath.Join(dir, "src"), outside} {
		err := os.MkdirAll(folder, 0o755)
		if err != nil {
			t.Fatal(err)
		}
	}

	putFile(t, filepath.Join(dir, "MODULE.bazel"), "module(name = \"p\")\n")
	putFile(t, filepath.Join(dir, ".rtly", "override.bazelrc"), bazelrc)
	putFile(t, filepath.Join(outside, "keep"), "keep")

	return dir
}

func putFile(t *testing.T, path, text string) {
	t.Helper()

	err := os.MkdirAll(filepath.Dir(path), 0o755)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(path, []byte(text), 0o600)
	if err != nil {
		t.Fatal(err)
	}
}

func kept(t *testing.T, path, want string) {
	t.Helper()

	got, err := os.ReadFile(path) //nolint:gosec // the test's own file
	if err != nil || string(got) != want {
		t.Errorf("%s holds %q, %v: want %q", path, got, err, want)
	}
}

func TestAHostileModuleNameIsNoPath(t *testing.T) {
	t.Parallel()

	dir := hostileProject(t,
		"# github.com/acme/x src\ncommon --override_module=../../../precious=y\n")
	outside := filepath.Join(dir, "..", "precious")

	if got := bazel.Locals(dir); len(got) != 0 {
		t.Errorf("listed %+v", got)
	}

	err := bazel.SyncLocals(dir, func(string) []byte { return nil })
	if err != nil {
		t.Error(err)
	}

	_, err = bazel.RemoveLocal(dir, "github.com/acme/x")
	if err != nil {
		t.Error(err)
	}

	kept(t, filepath.Join(outside, "keep"), "keep")
}

func TestNoLinkTakesAnOverrideOutOfTheProject(t *testing.T) {
	t.Parallel()

	rows := "# github.com/acme/x src\ncommon --override_module=keep=y\n" +
		"# github.com/acme/y src\ncommon --override_module=other=y\n"

	dir := hostileProject(t, rows)
	outside := filepath.Join(dir, "..", "precious")

	err := os.Symlink(outside, filepath.Join(dir, ".rtly", "override"))
	if err != nil {
		t.Skip(err)
	}

	_, err = bazel.RemoveLocal(dir, "github.com/acme/x")
	if err == nil {
		t.Error("removed through a link")
	}

	err = bazel.SetLocal(dir, "github.com/acme/z", filepath.Join(dir, "src"), nil)
	if err == nil {
		t.Error("wrote through a link")
	}

	kept(t, filepath.Join(outside, "keep"), "keep")

	found, err := os.ReadDir(outside)
	if err != nil || len(found) != 1 {
		t.Errorf("outside holds %v, %v", found, err)
	}
}

func TestALinkedOverrideListIsReplacedNotFollowed(t *testing.T) {
	t.Parallel()

	dir := hostileProject(t, "")
	outside := filepath.Join(dir, "..", "precious")
	list := filepath.Join(dir, ".rtly", "override.bazelrc")
	target := filepath.Join(outside, "keep")

	err := os.Remove(list)
	if err != nil {
		t.Fatal(err)
	}

	err = os.Symlink(target, list)
	if err != nil {
		t.Skip(err)
	}

	err = bazel.SetLocal(dir, "github.com/acme/x", filepath.Join(dir, "src"), nil)
	if err != nil {
		t.Fatal(err)
	}

	kept(t, target, "keep")
}
