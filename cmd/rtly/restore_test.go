package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/swap"
)

func libFile(name string) string {
	return filepath.Join(packagesDir, "github.com", "acme", "lib", ver100, name)
}

func TestARefusedChangeLeavesWhatItDidNotChange(t *testing.T) {
	t.Chdir(t.TempDir())
	put(t, libFile("rattlery.json"), "{}")
	put(t, libFile("lib.rattle"), "old")
	put(t, moduleFile, "module(name = \"app\")\n")

	held, err := os.Open(libFile("rattlery.json"))
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = held.Close() }() //nolint:errcheck // only read

	before, err := os.Stat(libFile("rattlery.json"))
	if err != nil {
		t.Fatal(err)
	}

	err = orAsBefore(func() error {
		put(t, libFile("lib.rattle"), "new")
		put(t, libFile("extra.rattle"), "new")

		return errUsage
	})
	if err == nil || err.Error() != errUsage.Error() {
		t.Fatal(err)
	}

	after, err := os.Stat(libFile("rattlery.json"))
	if err != nil || !os.SameFile(before, after) || !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("an unchanged file was written again", err)
	}

	if got := read(t, libFile("lib.rattle")); got != "old" {
		t.Fatal(got)
	}

	_, err = os.Stat(libFile("extra.rattle"))
	if !os.IsNotExist(err) {
		t.Fatal("an added file stayed", err)
	}
}

func TestARefusedChangeKeepsAnEditMadeDuringTheRun(t *testing.T) {
	t.Chdir(t.TempDir())
	put(t, moduleFile, "before")
	put(t, lock.FileName, "locked")

	err := orAsBefore(func() error {
		// The user's editor saves, and rtly writes over another file.
		put(t, moduleFile, "the user's own")

		return errors.Join(errUsage, swap.File(lock.FileName, []byte("rtly's"), newFilePerm))
	})
	if err == nil {
		t.Fatal("no error")
	}

	has(t, err.Error(), "changed by something else while rtly ran: "+moduleFile)
	lacks(t, err.Error(), lock.FileName)

	if got := read(t, moduleFile); got != "the user's own" {
		t.Fatal(got)
	}

	if got := read(t, lock.FileName); got != "locked" {
		t.Fatal(got)
	}
}

func TestAnEditThatRtlyWroteOverStaysToo(t *testing.T) {
	t.Chdir(t.TempDir())
	put(t, moduleFile, "before")

	err := orAsBefore(func() error {
		put(t, moduleFile, "the user's own")

		return errors.Join(
			errUsage,
			swap.File(moduleFile, []byte("the user's own and rtly's"), newFilePerm),
		)
	})
	if err == nil {
		t.Fatal("no error")
	}

	if got := read(t, moduleFile); got != "the user's own and rtly's" {
		t.Fatal(got)
	}
}
