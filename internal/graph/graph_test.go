package graph_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/graph"
)

const lockText = `[[package]]
name = "acme/app"
version = "1.0.0"
sha256 = "sha256:aa"
index = 1

[[package]]
name = "acme/lib"
version = "2.0.0"
sha256 = "sha256:bb"
index = 2

[[package]]
name = "acme/leaf"
version = "0.1.0"
sha256 = "sha256:cc"
index = 3
`

func project(t *testing.T, toml string) string {
	t.Helper()

	dir := t.TempDir()
	write(t, filepath.Join(dir, "rtly.lock"), lockText)

	if toml != "" {
		write(t, filepath.Join(dir, "rtly.toml"), toml)
	}

	manifest(
		t,
		dir,
		"acme/app",
		"1.0.0",
		`{"deps":[{"name":"acme/lib","version":"2.0.0"},{"name":"acme/leaf","version":"0.1.0"}]}`,
	)
	manifest(t, dir, "acme/lib", "2.0.0", `{"deps":[{"name":"acme/leaf","version":"0.1.0"}]}`)

	return dir
}

func write(t *testing.T, path, text string) {
	t.Helper()

	err := os.MkdirAll(filepath.Dir(path), 0o750)
	if err == nil {
		err = os.WriteFile(path, []byte(text), 0o600)
	}

	if err != nil {
		t.Fatal(err)
	}
}

func manifest(t *testing.T, dir, name, version, text string) {
	t.Helper()
	write(
		t,
		filepath.Join(dir, ".rtly", "pkgs", filepath.FromSlash(name), version, "rattlery.json"),
		text,
	)
}

func TestRootsAreWhatNothingDependsOn(t *testing.T) {
	t.Parallel()

	got, err := graph.Load(project(t, ""))
	if err != nil || len(got.Roots) != 1 || got.Roots[0] != "acme/app" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestRootsComeFromTheProjectFile(t *testing.T) {
	t.Parallel()

	got, err := graph.Load(project(t, "dependencies = [\"acme/app\", \"acme/lib\"]\n"))
	if err != nil || len(got.Roots) != 2 || !got.Direct("acme/lib") || got.Direct("acme/leaf") {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestRecordKeepsTheInferredRootsAndTheNewOne(t *testing.T) {
	t.Parallel()

	dir := project(t, "")

	err := graph.Record(dir, "acme/lib")
	if err != nil {
		t.Fatal(err)
	}

	got, err := graph.Load(dir)
	if err != nil || len(got.Roots) != 2 || !got.Direct("acme/app") || !got.Direct("acme/lib") {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestTreeShowsEveryLevel(t *testing.T) {
	t.Parallel()

	got, err := graph.Load(project(t, ""))
	if err != nil {
		t.Fatal(err)
	}

	want := "acme/app 1.0.0\n  acme/leaf 0.1.0 (not installed)\n  acme/lib 2.0.0\n    acme/leaf 0.1.0 (not installed)\n"
	if got.Tree() != want {
		t.Fatalf("%q", got.Tree())
	}
}

func TestWhyListsEveryPath(t *testing.T) {
	t.Parallel()

	got, err := graph.Load(project(t, ""))
	if err != nil {
		t.Fatal(err)
	}

	paths := got.Why("acme/leaf")
	if len(paths) != 2 || !strings.HasPrefix(paths[0], "acme/app 1.0.0 -> acme/leaf") ||
		!strings.Contains(paths[1], "acme/lib 2.0.0 -> acme/leaf") {
		t.Fatalf("%q", paths)
	}

	if len(got.Why("acme/none")) != 0 {
		t.Fatal("found a path to a package that is not there")
	}
}
