package pack

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

type vanishing struct {
	fs.FS

	name string
}

func (v vanishing) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(v.FS, name)
	if err != nil {
		return nil, fmt.Errorf("list: %w", err)
	}

	_ = os.Remove(v.name) //nolint:errcheck // gone after the first call

	return entries, nil
}

func TestBuildGoesOnWhenAFileGoesAwayAfterItWasListed(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	for _, name := range []string{"a", "b"} {
		err := os.WriteFile(filepath.Join(dir, name), []byte(name), fileMode)
		if err != nil {
			t.Fatal(err)
		}
	}

	tree := listed(dir, []File{{Path: "a", Size: 1}, {Path: "b", Size: 1}}, nil)
	tree.FS = vanishing{FS: tree.FS, name: filepath.Join(dir, "a")}

	_, err := build(tree)
	if err != nil || tree.opened["a"] || !tree.opened["b"] {
		t.Error(err, tree.opened)
	}
}
