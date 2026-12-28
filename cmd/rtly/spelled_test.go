package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/pack"
)

func TestPublishNamesARespeltManifest(t *testing.T) { //nolint:paralleltest // t.Chdir
	allRepo(t, &allHub{
		sent: 0, refused: 0, unlogged: 0, down: "", released: nil,
		status: 0, lists: "",
	})

	err := os.Rename(
		filepath.Join(loneDir, pack.ManifestFile),
		filepath.Join(loneDir, "Rattlery.json"),
	)
	if err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{{flagDryRun, loneDir}, {flagYes, loneDir}} {
		_, out := publishHere(t, args...)
		said(t, out, "rename Rattlery.json to rattlery.json")
		lacks(t, out, "CLASH")
	}
}
