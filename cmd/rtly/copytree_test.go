package main

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestCopyPackagesCopiesWhatCopyFSCopies(t *testing.T) {
	t.Parallel()

	from, into := t.TempDir(), filepath.Join(t.TempDir(), "copy")
	want := make([]string, 0, 204)
	want = append(want, "hollow", "run")

	for _, dir := range []string{"hollow", "deep/er"} {
		err := os.MkdirAll(filepath.Join(from, dir), 0o750)
		if err != nil {
			t.Fatal(err)
		}
	}

	script := []byte("#!/bin/sh")

	err := os.WriteFile(filepath.Join(from, "run"), script, 0o700) //nolint:gosec // run
	if err != nil {
		t.Fatal(err)
	}

	for index := range 200 {
		name := "deep/er/" + strconv.Itoa(index)
		want = append(want, name)

		err = os.WriteFile(filepath.Join(from, name), []byte(name), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	want = append(want, "locked", "locked/file")

	lockFolder(t, filepath.Join(from, "locked"))

	err = copyPackages(into, from)
	if err != nil {
		t.Fatal(err)
	}

	old := filepath.Join(t.TempDir(), "old")

	err = os.CopyFS(old, os.DirFS(from))
	if err != nil {
		t.Fatal(err)
	}

	sameFiles(t, old, into, want)

	err = copyPackages(into, from)
	if err == nil {
		t.Fatal("a file that is there was written over")
	}

	removed(t, into, old)
}

func removed(t *testing.T, dirs ...string) {
	t.Helper()

	for _, dir := range dirs {
		err := removeTree(dir)
		if err != nil {
			t.Fatal(err)
		}

		_, err = os.Stat(dir)
		if !os.IsNotExist(err) {
			t.Fatalf("still there: %v", err)
		}
	}
}

func lockFolder(t *testing.T, dir string) {
	t.Helper()

	err := os.Mkdir(dir, 0o750)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(filepath.Join(dir, "file"), nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	err = os.Chmod(dir, 0o500) //nolint:gosec // a test folder
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:errcheck,gosec // so it can be removed
}

func sameFiles(t *testing.T, from, into string, names []string) {
	t.Helper()

	for _, name := range names {
		was, now := seen(t, from, name), seen(t, into, name)
		if was != now {
			t.Errorf("%s differs: %q and %q", name, was, now)
		}
	}
}

func seen(t *testing.T, folder, name string) string {
	t.Helper()

	path := filepath.Join(folder, name)

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	var data []byte

	if !info.IsDir() {
		data, err = os.ReadFile(path) //nolint:gosec // a test folder
		if err != nil {
			t.Fatal(err)
		}
	}

	return info.Mode().String() + " " + string(data)
}
