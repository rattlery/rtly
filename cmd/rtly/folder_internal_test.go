package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/pack"
)

func TestRepoFolder(t *testing.T) {
	t.Parallel()

	top := t.TempDir()
	nested := filepath.Join(top, "libs", "hex")

	err := os.MkdirAll(nested, 0o750)
	if err != nil {
		t.Fatal(err)
	}

	_, err = pack.Git(t.Context(), top, "init", "-q")
	if err != nil {
		t.Fatal(err)
	}

	for dir, want := range map[string]string{top: "", nested: "libs/hex"} {
		if got := repoFolder(t.Context(), dir); got != want {
			t.Errorf("%s: got %q, want %q", dir, got, want)
		}
	}
}
