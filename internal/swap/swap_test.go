package swap_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/rattlery/rtly/internal/swap"
)

const (
	before = "module(name = \"app\")\n"
	after  = "module(name = \"next\")\n"
)

func holds(t *testing.T, path, want string) {
	t.Helper()

	got, err := os.ReadFile(path) //nolint:gosec // a test folder
	if err != nil || string(got) != want {
		t.Errorf("%s holds %q, want %q: %v", path, got, want, err)
	}
}

func place(t *testing.T, path string, perm os.FileMode) {
	t.Helper()

	err := os.WriteFile(path, []byte(before), perm)
	if err != nil {
		t.Fatal(err)
	}
}

// A second name for the old file still holds the old text, so the old file was never cut short.
func TestTheOldFileIsNeverCutShort(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path, second := filepath.Join(dir, "MODULE.bazel"), filepath.Join(dir, "second")
	place(t, path, 0o640)

	err := os.Link(path, second)
	if err != nil {
		t.Skip("no hard links here:", err)
	}

	err = swap.File(path, []byte(after), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	holds(t, path, after)
	holds(t, second, before)

	info, err := os.Stat(path)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o640 {
		t.Errorf("mode %v %v", info.Mode(), err)
	}

	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 2 {
		t.Errorf("left behind: %v %v", left, err)
	}
}

func TestANewFileIsWritten(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "rtly.toml")

	err := swap.File(path, []byte(after), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	holds(t, path, after)
}

func TestALinkStaysALink(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	target, link := filepath.Join(dir, "target"), filepath.Join(dir, "link")
	place(t, target, 0o600)

	err := os.Symlink(target, link)
	if err != nil {
		t.Skip("no links here:", err)
	}

	err = swap.File(link, []byte(after), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	holds(t, target, after)

	_, err = os.Readlink(link)
	if err != nil {
		t.Error("the link is gone:", err)
	}
}

func TestAReadOnlyFileIsLeftAlone(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "MODULE.bazel")
	place(t, path, 0o400)

	if os.Getuid() == 0 {
		t.Skip("root writes everything")
	}

	err := swap.File(path, []byte(after), 0o600)
	if err == nil {
		t.Error("a read-only file was replaced")
	}

	holds(t, path, before)
}
