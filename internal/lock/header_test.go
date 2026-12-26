package lock_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/lock"
)

func TestWriteLeavesACRLFCheckoutOfTheSameRowsAlone(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	file := lock.File{Packages: []lock.Package{{
		Name:      "github.com/acme/hex",
		Version:   v100,
		SHA256:    "a",
		Publisher: "",
		Index:     1,
		Direct:    true,
	}}}
	checkedOut := strings.ReplaceAll(string(file.Encode()), "\n", "\r\n")

	err := lock.Replace(dir, []byte(checkedOut))
	if err != nil {
		t.Fatal(err)
	}

	err = lock.Write(dir, file)
	if err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(lock.Path(dir))
	if err != nil || string(data) != checkedOut {
		t.Fatalf("%q %v", data, err)
	}
}

func TestWriteAddsTheHeaderOnlyWithAChange(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	one := lock.Package{
		Name:      "github.com/acme/hex",
		Version:   "1.0.0",
		SHA256:    "a",
		Publisher: "",
		Index:     1,
		Direct:    true,
	}
	file := lock.File{Packages: []lock.Package{one}}

	err := lock.Replace(dir, file.Encode())
	if err != nil {
		t.Fatal(err)
	}

	for _, step := range []struct {
		version string
		headed  bool
	}{{"1.0.0", false}, {"1.1.0", true}, {"1.1.0", true}} {
		file.Packages[0].Version = step.version

		err = lock.Write(dir, file)
		if err != nil {
			t.Fatal(err)
		}

		data, err := os.ReadFile(lock.Path(dir))
		if err != nil {
			t.Fatal(err)
		}

		headed := strings.HasPrefix(string(data), "# Written by rtly,")
		if headed != step.headed || strings.Count(string(data), "# Commands:") > 1 {
			t.Fatalf("%s: %s", step.version, data)
		}

		got, err := lock.Parse(data)
		if err != nil || len(got.Packages) != 1 || got.Packages[0].Version != step.version {
			t.Fatal(got, err)
		}
	}
}

func TestALockWithTheHeaderKeepsItsLineEnds(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	err := lock.Write(dir, lock.File{Packages: nil})
	if err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(lock.Path(dir))
	if err != nil {
		t.Fatal(err)
	}

	crlf := bytes.ReplaceAll(raw, []byte("\n"), []byte("\r\n"))

	err = os.WriteFile(lock.Path(dir), crlf, 0o600) //nolint:gosec // a temp folder
	if err != nil {
		t.Fatal(err)
	}

	err = lock.Write(dir, lock.File{Packages: nil})
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(lock.Path(dir))
	if err != nil || !bytes.Equal(got, crlf) {
		t.Errorf("%v: %q", err, got)
	}
}
