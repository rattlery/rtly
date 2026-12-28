package pack_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/pack"
)

func link(t *testing.T, target, name string) {
	t.Helper()

	err := os.Symlink(filepath.FromSlash(target), name)
	if err != nil {
		t.Skip(err)
	}
}

func TestPackStoresALinkInsideTheProjectAsACopy(t *testing.T) {
	t.Parallel()

	dir := project(t)
	link(t, "../a.txt", filepath.Join(dir, "src", "linked.txt"))

	res, err := pack.Pack(dir)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Contains(names(t, res.Archive), "src/linked.txt") {
		t.Errorf("archive %v", names(t, res.Archive))
	}

	dest := t.TempDir()

	err = pack.CopyTree(dir, dest)
	if err != nil {
		t.Fatal(err)
	}

	body, err := os.ReadFile(filepath.Join(dest, "src", "linked.txt")) //nolint:gosec // test folder
	if err != nil || string(body) != "a" {
		t.Errorf("%q %v", body, err)
	}
}

func TestPackNamesALinkItCannotCopy(t *testing.T) {
	t.Parallel()

	outside := filepath.Join(t.TempDir(), "secret")

	err := os.WriteFile(outside, []byte("s"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	for target, want := range map[string]string{
		outside:   "leaves the package",
		".env":    "leaves out",
		"src":     "leaves out",
		"missing": "broken link",
	} {
		dir := project(t)
		link(t, target, filepath.Join(dir, "odd"))

		_, err := pack.Pack(dir)
		if !errors.Is(err, pack.ErrUnsafe) || !strings.Contains(err.Error(), "odd is a ") ||
			!strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", target, err)
		}
	}
}

func TestPackWalksALinkedFolderAsItsTarget(t *testing.T) {
	t.Parallel()

	dir := project(t)
	linked := filepath.Join(t.TempDir(), "l")
	link(t, dir, linked)
	samePack(t, dir, linked)
}

func samePack(t *testing.T, dir, linked string) {
	t.Helper()

	want, err := pack.Pack(dir)
	if err != nil {
		t.Fatal(err)
	}

	got, err := pack.Pack(linked)
	if err != nil {
		t.Fatal(err)
	}

	if len(want.Files) == 0 || !bytes.Equal(got.Archive, want.Archive) {
		t.Errorf("%v, not %v", got.Files, want.Files)
	}
}
