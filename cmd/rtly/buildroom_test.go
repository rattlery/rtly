package main

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/core/claims"
)

func TestRecheckBuildRoom(t *testing.T) {
	const plenty, little = uint64(buildNeeds), uint64(buildNeeds - 1)

	for name, row := range map[string]struct {
		set, said      string
		temp, cache    uint64
		memory, cached bool
	}{
		"temp has room":   {set: "", said: "", temp: plenty, cache: plenty, memory: false, cached: false},
		"memory disk":     {set: "", said: "memory", temp: plenty, cache: plenty, memory: true, cached: true},
		"small temp":      {set: "", said: "GB free", temp: little, cache: plenty, memory: false, cached: true},
		"nowhere":         {set: "", said: "", temp: little, cache: little, memory: false, cached: false},
		"own temp folder": {set: "/mine", said: "", temp: little, cache: plenty, memory: true, cached: false},
	} {
		t.Run(name, func(t *testing.T) {
			cache := t.TempDir()
			t.Setenv("TMPDIR", row.set)

			var warns bytes.Buffer

			temp := os.TempDir()
			work := filepath.Join(cache, "work")
			runner := &bazelRunner{
				path: "", rattle: "", cache: filepath.Join(cache, "bazel"),
				opts: claims.Options{StatedNames: false, RepoRules: false, Sources: nil},
				out:  nil, warn: log.New(&warns, "", 0), ticks: nil,
				free: func(dir string) (uint64, bool) {
					if dir == work {
						return row.cache, true
					}

					return row.temp, true
				},
				memory: func(dir string) bool { return row.memory && dir == temp },
				tick:   0, limit: 0,
			}

			want := temp
			if row.cached {
				want = work
			}

			got := runner.buildRoom()
			if got != want || !strings.Contains(warns.String(), row.said) ||
				(row.said == "") != (warns.Len() == 0) {
				t.Fatalf("%s: %q", got, warns.String())
			}
		})
	}
}

func TestRecheckEmptiesItsFolder(t *testing.T) {
	t.Setenv("TMPDIR", "")
	t.Chdir(t.TempDir())

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(fakeFile, []byte("crash"), ownerFile)
	if err != nil {
		t.Fatal(err)
	}

	cache := t.TempDir()
	work := filepath.Join(cache, "work")
	runner := &bazelRunner{
		path: self, rattle: t.TempDir(), cache: filepath.Join(cache, "bazel"),
		opts: claims.Options{StatedNames: false, RepoRules: false, Sources: nil},
		out:  nil, warn: log.New(&bytes.Buffer{}, "", 0), ticks: nil,
		free:   func(string) (uint64, bool) { return buildNeeds, true },
		memory: func(dir string) bool { return dir != work },
		tick:   0, limit: 0,
	}

	plan := new(claims.Plan)
	plan.Library = path.Base(libName)

	libs, err := runner.build(context.Background(), ".", []claims.Plan{*plan})
	if err != nil || len(libs) != 1 || !errors.Is(libs[0].why, errBazelFailed) {
		t.Fatal(libs, err)
	}

	left, err := os.ReadDir(work)
	if err != nil || len(left) != 0 {
		t.Fatal(left, err)
	}
}

func TestRecheckReasonStartsWithAWholeLine(t *testing.T) {
	t.Parallel()

	const cause = "error: can't write std.theorem: No space left on device\n"

	long := strings.Repeat("b's stack counts as 1 GiB ", stderrTail/8) + "\n" +
		"note\n" + cause + "ERROR: Build did NOT complete successfully\n"

	for name, row := range map[string][2]string{
		"cut":   {long, cause + "note\n" + cause},
		"whole": {"out of memory\n", "out of memory\n"},
		"first": {cause + "more\n", cause + "more\n"},
	} {
		if got := string(lastSaid([]byte(row[0]))); !strings.HasPrefix(got, row[1]) {
			t.Errorf("%s: %q", name, got)
		}
	}
}
