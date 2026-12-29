package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInstallWaitsForABusyProgram(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	from, target := filepath.Join(dir, "built"), filepath.Join(dir, "tool.exe")
	writeFile(t, from, "new")
	writeFile(t, target, "old")

	open, err := os.Open(target) //nolint:gosec // a file of this test
	if err != nil {
		t.Fatal(err)
	}

	closed := make(chan error, 1)

	time.AfterFunc(500*time.Millisecond, func() { closed <- open.Close() })

	err = copyProgram(from, target)
	if err != nil || <-closed != nil || read(t, target) != "new" {
		t.Fatal("a moment's hold ended the install:", err)
	}
}

func TestInstallSaysWhatHoldsABusyProgram(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	from, target := filepath.Join(dir, "built"), filepath.Join(dir, "tool.exe")
	writeFile(t, from, "new")
	writeFile(t, target, "old")

	open, err := os.Open(target) //nolint:gosec // a file of this test
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = open.Close() }() //nolint:errcheck // only read

	err = copyProgram(from, target)
	if err == nil || !strings.Contains(err.Error(), "if it is running, stop it") ||
		!strings.Contains(err.Error(), "still holds the file") {
		t.Fatal("a lasting hold:", err)
	}

	left, err := filepath.Glob(filepath.Join(dir, ".rtly-*"))
	if err != nil || len(left) != 0 {
		t.Fatal("left over:", left, err)
	}
}
