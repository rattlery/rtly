package foldertrust_test

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/rattlery/rtly/internal/foldertrust"
)

func TestANameThatCouldRewriteTheLineIsQuoted(t *testing.T) {
	t.Parallel()

	for _, odd := range []rune{'\n', '\r', 0x1b, 0x200f, 0x202e} {
		name := "a" + string(odd) + "b"
		if got := foldertrust.Shown(name); got != strconv.Quote(name) {
			t.Error(got)
		}
	}

	for _, name := range []string{"my project", "x$(calc)", "a & calc", "Zürich"} {
		if got := foldertrust.Shown(name); got != name {
			t.Error(got)
		}
	}
}

//nolint:paralleltest // ownConfig sets the environment
func TestOnlyAWideFolderIsWarnedOf(t *testing.T) {
	base := ownConfig(t)
	home := folder(t, base, "people", "me")

	for _, name := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(name, home)
	}

	downloads := folder(t, home, "Downloads")
	drive := filepath.VolumeName(home) + string(os.PathSeparator)

	for _, wide := range []string{home, filepath.Dir(home), downloads, os.TempDir(), drive} {
		if foldertrust.Warning(wide) == "" {
			t.Error("no warning:", wide)
		}
	}

	for _, narrow := range []string{folder(t, home, "project"), folder(t, downloads, "project")} {
		if warning := foldertrust.Warning(narrow); warning != "" {
			t.Error(narrow, warning)
		}
	}
}

//nolint:paralleltest // ownConfig sets the environment
func TestAWriteAtTheSameMomentBringsNothingBack(t *testing.T) {
	base := ownConfig(t)
	gone := folder(t, base, "gone")

	others := make([]string, 12)
	for place := range others {
		others[place] = folder(t, base, "other"+strconv.Itoa(place))
	}

	trust(t, gone)

	var all sync.WaitGroup

	for _, other := range others {
		all.Go(func() {
			_, err := foldertrust.Add(t.Context(), other)
			if err != nil {
				t.Error(err)
			}
		})
	}

	all.Go(func() {
		_, err := foldertrust.Remove(t.Context(), gone)
		if err != nil {
			t.Error(err)
		}
	})
	all.Wait()

	uncovered(t, gone)
	covered(t, others...)
}
