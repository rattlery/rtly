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
	want := make([]string, 0, 202)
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

	err = copyPackages(into, from)
	if err != nil {
		t.Fatal(err)
	}

	sameFiles(t, from, into, want)

	err = copyPackages(into, from)
	if err == nil {
		t.Fatal("a file that is there was written over")
	}

	err = removeTree(into)
	if err != nil {
		t.Fatal(err)
	}

	_, err = os.Stat(into)
	if !os.IsNotExist(err) {
		t.Fatalf("still there: %v", err)
	}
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
