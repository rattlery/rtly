package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCacheCleanRemovesOnlyItsOwnFiles(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("RTLY_CACHE", dir)

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("LOCALAPPDATA", home)
	t.Setenv("XDG_CACHE_HOME", home)

	own := filepath.Join(dir, strings.Repeat("a", 64))
	other := filepath.Join(dir, "notes.txt")

	writeFile(t, own, "x")
	writeFile(t, other, "y")

	code, out, errText := runCLI(t, cmdCache, cacheClean)
	if code != exitOK || !strings.Contains(out, "Removed 1 file,") {
		t.Fatal(code, out, errText)
	}

	_, ownErr := os.Stat(own)
	_, otherErr := os.Stat(other)

	if ownErr == nil || otherErr != nil {
		t.Fatal(ownErr, otherErr)
	}
}
