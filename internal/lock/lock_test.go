package lock_test

import (
	"testing"

	"github.com/rattlery/rtly/internal/lock"
)

func TestRoundTrip(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	var file lock.File

	file = file.With(
		lock.Package{Name: "b/two", Version: "1.0.0", SHA256: "sha256:aa", Publisher: "", Index: 7},
	)
	file = file.With(
		lock.Package{Name: "a/one", Version: "0.1.0", SHA256: "sha256:bb", Publisher: "", Index: 3},
	)
	file = file.With(
		lock.Package{Name: "b/two", Version: "1.1.0", SHA256: "sha256:cc", Publisher: "", Index: 9},
	)

	err := lock.Write(dir, file)
	if err != nil {
		t.Fatal(err)
	}

	got, err := lock.Read(dir)
	if err != nil {
		t.Fatal(err)
	}

	if len(got.Packages) != 2 || got.Packages[0].Name != "a/one" ||
		got.Packages[1].Version != "1.1.0" {
		t.Fatalf("got %+v", got)
	}
}

func TestPublisherRoundTrips(t *testing.T) {
	t.Parallel()

	in := lock.File{Packages: []lock.Package{
		{Name: "a/b", Version: "1.0.0", SHA256: "sha256:x", Publisher: "import:github:7", Index: 3},
	}}

	got, err := lock.Parse(in.Encode())
	if err != nil || got.Packages[0] != in.Packages[0] {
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
