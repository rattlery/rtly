package pack_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/pack"
)

func packAfter(t *testing.T, change func(name string)) error {
	t.Helper()

	dir := project(t)
	listing := pack.NewListing(dir)

	_, err := listing.Sources()
	if err != nil {
		t.Fatal(err)
	}

	name := filepath.Join(dir, "a.txt")

	err = os.Remove(name)
	if err != nil {
		t.Fatal(err)
	}

	change(name)

	_, err = listing.Pack()
	if err != nil {
		return fmt.Errorf("pack: %w", err)
	}

	return nil
}

func TestPackRefusesAFileSwappedForALinkThatLeaves(t *testing.T) {
	t.Parallel()

	outside := filepath.Join(t.TempDir(), "secret")

	err := os.WriteFile(outside, []byte("s"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	err = packAfter(t, func(name string) { link(t, outside, name) })
	if !errors.Is(err, pack.ErrUnsafe) {
		t.Error(err)
	}
}

func TestPackStopsWhenAListedFileIsGone(t *testing.T) {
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
		err := packAfter(t, change)
		if !errors.Is(err, pack.ErrChanged) {
			t.Error(what, err)
		}
	}
}
