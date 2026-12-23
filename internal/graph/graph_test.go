package graph_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/graph"
)

const lockText = `[[package]]
name = "github.com/acme/app"
version = "1.0.0"
sha256 = "sha256:aa"
index = 1

[[package]]
name = "github.com/acme/lib"
version = "2.0.0"
sha256 = "sha256:bb"
index = 2

[[package]]
name = "github.com/acme/leaf"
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
		"github.com/acme/app",
		"1.0.0",
		`{"deps":[{"name":"github.com/acme/lib","version":"2.0.0"},{"name":"github.com/acme/leaf","version":"0.1.0"}]}`,
	)
	manifest(
		t,
		dir,
		"github.com/acme/lib",
		"2.0.0",
		`{"deps":[{"name":"github.com/acme/leaf","version":"0.1.0"}]}`,
	)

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
	if err != nil || len(got.Roots) != 1 || got.Roots[0] != "github.com/acme/app" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestRootsComeFromTheProjectFile(t *testing.T) {
	t.Parallel()

	got, err := graph.Load(
		project(t, "dependencies = [\"github.com/acme/app\", \"github.com/acme/lib\"]\n"),
	)
	if err != nil || len(got.Roots) != 2 || !got.Direct("github.com/acme/lib") ||
		got.Direct("github.com/acme/leaf") {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestRecordKeepsTheInferredRootsAndTheNewOne(t *testing.T) {
	t.Parallel()

	dir := project(t, "")

	err := graph.Record(dir, "github.com/acme/lib")
	if err != nil {
		t.Fatal(err)
	}

	got, err := graph.Load(dir)
	if err != nil || len(got.Roots) != 2 || !got.Direct("github.com/acme/app") ||
		!got.Direct("github.com/acme/lib") {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestTreeShowsEveryLevel(t *testing.T) {
	t.Parallel()

	got, err := graph.Load(project(t, ""))
	if err != nil {
		t.Fatal(err)
	}

	want := "github.com/acme/app 1.0.0\n  github.com/acme/leaf 0.1.0 (not installed)\n" +
		"  github.com/acme/lib 2.0.0\n    github.com/acme/leaf 0.1.0 (not installed)\n"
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

	paths := got.Why("github.com/acme/leaf")
	if len(paths) != 2 ||
		!strings.HasPrefix(paths[0], "github.com/acme/app 1.0.0 -> github.com/acme/leaf") ||
		!strings.Contains(paths[1], "github.com/acme/lib 2.0.0 -> github.com/acme/leaf") {
		t.Fatalf("%q", paths)
	}

	if len(got.Why("github.com/acme/none")) != 0 {
		t.Fatal("found a path to a package that is not there")
	}
}

//nolint:funlen // one prune story told in steps
func TestPruneKeepsSharedDependency(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	write(t, filepath.Join(dir, "rtly.lock"), `[[package]]
name = "github.com/acme/app"
version = "1.0.0"
sha256 = "sha256:aa"
index = 1
direct = true

[[package]]
name = "github.com/acme/other"
version = "1.0.0"
sha256 = "sha256:bb"
index = 2

[[package]]
name = "github.com/acme/leaf"
version = "0.1.0"
sha256 = "sha256:cc"
index = 3
`)
	manifest(
		t,
		dir,
		"github.com/acme/app",
		"1.0.0",
		`{"deps":[{"name":"github.com/acme/other","version":"1.0.0"},{"name":"github.com/acme/leaf","version":"0.1.0"}]}`,
	)
	manifest(
		t,
		dir,
		"github.com/acme/other",
		"1.0.0",
		`{"deps":[{"name":"github.com/acme/leaf","version":"0.1.0"}]}`,
	)
	manifest(t, dir, "github.com/acme/leaf", "0.1.0", `{"deps":[]}`)

	dropped, err := graph.Prune(dir)
	if err != nil || len(dropped) != 0 {
		t.Fatalf("everything is needed: %v %v", dropped, err)
	}

	write(t, filepath.Join(dir, "rtly.toml"), "dependencies = []\n")
	manifest(
		t,
		dir,
		"github.com/acme/app",
		"1.0.0",
		`{"deps":[{"name":"github.com/acme/other","version":"1.0.0"}]}`,
	)

	dropped, err = graph.Prune(dir)
	if err != nil || len(dropped) != 0 {
		t.Fatalf("leaf is still needed by other: %v %v", dropped, err)
	}

	manifest(t, dir, "github.com/acme/app", "1.0.0", `{"deps":[]}`)

	dropped, err = graph.Prune(dir)
	if err != nil || strings.Join(dropped, ",") != "github.com/acme/leaf,github.com/acme/other" {
		t.Fatalf("want both dropped: %v %v", dropped, err)
	}
}
