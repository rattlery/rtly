package lock_test

import (
	"testing"

	"github.com/rattlery/rtly/internal/lock"
)

const (
	v100    = "1.0.0"
	v110    = "1.1.0"
	nameOne = "github.com/a/one"
)

func TestRoundTrip(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	var file lock.File

	file = file.With(
		&lock.Package{
			Name:      "github.com/b/two",
			Version:   v100,
			SHA256:    "sha256:aa",
			Publisher: "",
			Index:     7,
			Direct:    false,
		},
	)
	file = file.With(
		&lock.Package{
			Name:      nameOne,
			Version:   "0.1.0",
			SHA256:    "sha256:bb",
			Publisher: "",
			Index:     3,
			Direct:    false,
		},
	)
	file = file.With(
		&lock.Package{
			Name:      "github.com/b/two",
			Version:   v110,
			SHA256:    "sha256:cc",
			Publisher: "",
			Index:     9,
			Direct:    false,
		},
	)

	err := lock.Write(dir, file)
	if err != nil {
		t.Fatal(err)
	}

	got, err := lock.Read(dir)
	if err != nil {
		t.Fatal(err)
	}

	if len(got.Packages) != 2 || got.Packages[0].Name != nameOne ||
		got.Packages[1].Version != v110 {
		t.Fatalf("got %+v", got)
	}
}

func TestPublisherRoundTrips(t *testing.T) {
	t.Parallel()

	input := lock.File{Packages: []lock.Package{
		{
			Name:      "github.com/a/b",
			Module:    "rtly_github.com_a_b",
			Version:   v100,
			SHA256:    "sha256:x",
			Publisher: "import:github:7",
			Index:     3,
			Direct:    false,
		},
	}}

	got, err := lock.Parse(input.Encode())
	if err != nil || got.Packages[0] != input.Packages[0] {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestMissingLockIsEmpty(t *testing.T) {
	t.Parallel()

	got, err := lock.Read(t.TempDir())
	if err != nil || len(got.Packages) != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestMalformedIsRefused(t *testing.T) {
	t.Parallel()

	bad := []string{
		"name = \"x\"\n",
		"[[package]]\nname = x\n",
		"[[package]]\nname = \"x\"\n",
		"[[package]]\nbogus = \"x\"\n",
	}

	for _, text := range bad {
		_, err := lock.Parse([]byte(text))
		if err == nil {
			t.Fatalf("accepted %q", text)
		}
	}
}

func TestDirectRoundTripsAndSticks(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	var file lock.File

	file = file.With(
		&lock.Package{
			Name:      nameOne,
			Version:   v100,
			SHA256:    "sha256:aa",
			Publisher: "",
			Index:     1,
			Direct:    true,
		},
	)
	file = file.With(
		&lock.Package{
			Name:      nameOne,
			Version:   v110,
			SHA256:    "sha256:bb",
			Publisher: "",
			Index:     2,
			Direct:    false,
		},
	)

	err := lock.Write(dir, file)
	if err != nil {
		t.Fatal(err)
	}

	got, err := lock.Read(dir)
	if err != nil {
		t.Fatal(err)
	}

	if len(got.Packages) != 1 || !got.Packages[0].Direct || got.Packages[0].Version != v110 {
		t.Fatalf("got %+v", got)
	}
}

func TestMovedLeavesAQueryAlone(t *testing.T) {
	t.Parallel()

	for _, query := range []string{"json parser", "json and/or yaml", "input/output parser"} {
		if got := lock.Moved(query); got != query {
			t.Errorf("%q became %q", query, got)
		}
	}
}
