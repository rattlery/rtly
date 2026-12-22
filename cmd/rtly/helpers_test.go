package main

import (
	"os"
	"path/filepath"
	"testing"
)

func installManifest(t *testing.T, pkg, manifest string) {
	t.Helper()

	dir := filepath.Join(".rtly", "pkgs", filepath.FromSlash(pkg))

	err := os.MkdirAll(dir, 0o750)
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(dir, "rattlery.json"), manifest)
}
