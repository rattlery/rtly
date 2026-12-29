package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewRefusesALinkedFolder(t *testing.T) {
	t.Parallel()

	link := filepath.Join(t.TempDir(), "linked")

	err := os.Symlink(t.TempDir(), link)
	if err != nil {
		t.Skip("no symlinks here:", err)
	}

	if freeFolder(link) == nil {
		t.Error("a link to an empty folder passed")
	}
}
