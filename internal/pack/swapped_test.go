package pack_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/pack"
)

const removed = "a.txt"

func packAfter(t *testing.T, change func(name string)) (pack.Result, error) {
	t.Helper()

	dir := project(t)
	listing := pack.NewListing(dir)

	_, err := listing.Sources()
	if err != nil {
		t.Fatal(err)
	}

	name := filepath.Join(dir, removed)

	err = os.Remove(name)
	if err != nil {
		t.Fatal(err)
	}

	change(name)

	packed, err := listing.Pack()
	if err != nil {
		return packed, fmt.Errorf("pack: %w", err)
	}

	return packed, nil
}

func TestPackRefusesAFileSwappedForALinkThatLeaves(t *testing.T) {
	t.Parallel()

	outside := filepath.Join(t.TempDir(), "secret")

	err := os.WriteFile(outside, []byte("s"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	_, err = packAfter(t, func(name string) { link(t, outside, name) })
	if !errors.Is(err, pack.ErrUnsafe) {
		t.Error(err)
	}
}

func TestPackWarnsWhenAListedFileIsGone(t *testing.T) {
	t.Parallel()

	changes := map[string]func(string){
		"removed": func(string) {},
		"a folder": func(name string) {
			err := os.Mkdir(name, 0o750)
			if err != nil {
				t.Fatal(err)
			}
		},
	}
	for what, change := range changes {
		packed, err := packAfter(t, change)
		if err != nil {
			t.Fatal(what, err)
		}

		listed := slices.ContainsFunc(
			packed.Files,
			func(file pack.File) bool { return file.Path == removed },
		)
		if listed || len(packed.Warnings) != 1 ||
			!strings.HasSuffix(packed.Warnings[0], "run it again: "+removed) {
			t.Error(what, packed.Files, packed.Warnings)
		}
	}
}
