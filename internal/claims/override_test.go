package claims_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

type overrides struct {
	home, dir, old, fresh, other string
}

func newOverrides(t *testing.T) overrides {
	t.Helper()
	t.Setenv("RATTLE_HOME", "")

	home := t.TempDir()
	out := overrides{
		home:  home,
		dir:   t.TempDir(),
		old:   filepath.Join(home, "workspaces", "aaaa", "rattle"),
		fresh: filepath.Join(home, "workspaces", "bbbb", "rattle"),
		other: filepath.Join(t.TempDir(), "rattle"),
	}

	for _, space := range []string{out.old, out.fresh, out.other} {
		err := os.MkdirAll(filepath.Join(space, "build"), 0o700)
		if err != nil {
			t.Fatal(err)
		}

		writeFile(t, filepath.Join(space, "build", "rattle"), space)
	}

	return out
}

func moduleWith(path string) string {
	return "bazel_dep(name = \"rattle\")\nlocal_path_override(module_name = \"rattle\", path = \"" +
		filepath.ToSlash(path) + "\")\n"
}

func (o *overrides) use(t *testing.T, path string) string {
	t.Helper()
	writeFile(t, filepath.Join(o.dir, "MODULE.bazel"), moduleWith(path))

	notes, err := claims.UseToolchain(o.dir, o.home, o.fresh, "")
	if err != nil || len(notes) != 1 || !strings.Contains(notes[0], "line 2") {
		t.Fatalf("%s: %q %v", path, notes, err)
	}

	return readText(t, filepath.Join(o.dir, "MODULE.bazel"))
}

func TestUseToolchainMovesOnlyALineRtlyWrote(t *testing.T) {
	made := newOverrides(t)

	if got := made.use(t, made.other); got != moduleWith(made.other) {
		t.Fatalf("hand-written path changed: %s", got)
	}

	// rtly 0.14 wrote the workspace itself, which may still be the installed one.
	if got := made.use(t, made.fresh); got != moduleWith(claims.Link) {
		t.Fatalf("current path kept: %s", got)
	}

	// Windows cannot rename a link over another one.
	err := os.Remove(filepath.Join(made.dir, ".rtly", "rattle"))
	if err != nil {
		t.Fatal(err)
	}

	if got := made.use(t, made.old); got != moduleWith(claims.Link) {
		t.Fatalf("own path kept: %s", got)
	}

	made.linked(t)
	writeFile(t, filepath.Join(made.other, "MODULE.bazel"), "module(name = \"rattle\")\n")
	t.Setenv("RATTLE_HOME", filepath.Dir(made.other))
	made.mismatch(t, "run rtly toolchain install here")
	t.Setenv("RATTLE_HOME", "")

	err = os.RemoveAll(made.fresh)
	if err != nil {
		t.Fatal(err)
	}

	if runtime.GOOS == "linux" && runtime.GOARCH == "amd64" {
		made.mismatch(t, "that is not here")
	}
}

func (o *overrides) linked(t *testing.T) {
	t.Helper()

	target, err := os.Readlink(filepath.Join(o.dir, ".rtly", "rattle"))
	if err != nil || target != o.fresh {
		t.Fatal(target, err)
	}

	if readText(t, filepath.Join(o.dir, ".bazelignore")) != ".rtly\n" ||
		readText(t, filepath.Join(o.dir, ".rtly", ".gitignore")) != "*\n" {
		t.Fatal("the link is not kept out of bazel and git")
	}
}

func (o *overrides) mismatch(t *testing.T, want string) {
	t.Helper()

	note := claims.Mismatch(o.dir, o.home, "")
	if !strings.Contains(note, want) {
		t.Fatalf("no %q in %q", want, note)
	}
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()

	err := os.WriteFile(path, []byte(text), 0o600)
	if err != nil {
		t.Fatal(err)
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path) //nolint:gosec // a file of this test
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}
