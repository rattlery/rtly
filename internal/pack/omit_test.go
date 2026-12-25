package pack_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/rtly/internal/pack"
)

const (
	rootBuild = "BUILD"
	rootLib   = "rattle_library()\n"
)

func repo(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := t.TempDir()

	for name, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(full), 0o750)
		if err != nil {
			t.Fatal(err)
		}

		err = os.WriteFile(full, []byte(body), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	_, err := pack.Git(t.Context(), dir, "init", "-q")
	if err != nil {
		t.Fatal(err)
	}

	return dir
}

func paths(t *testing.T, dir string) []string {
	t.Helper()

	files, err := pack.Sources(dir)
	if err != nil {
		t.Fatal(err)
	}

	out := make([]string, 0, len(files))
	for _, file := range files {
		out = append(out, file.Path)
	}

	return out
}

func TestSourcesLeaveOutWhatGitIgnoresButNotWhatTheBuildNeeds(t *testing.T) {
	t.Parallel()

	dir := repo(t, map[string]string{
		".gitignore":   "secrets.txt\ntarget/\ngen.rt\nsrc/made.rt\n",
		rootBuild:      "rattle_library(name = \"a\", srcs = [\"gen.rt\"])\n",
		"gen.rt":       "g",
		"src/made.rt":  "m",
		"secrets.txt":  "s",
		"target/x.rs":  "x",
		"web/[id].txt": "w",
	})

	got := paths(t, dir)
	if !slices.Equal(got, []string{rootBuild, "gen.rt", "src/made.rt"}) {
		t.Errorf("sources %v", got)
	}

	notes := strings.Join(pack.Notes(dir), "\n")
	for _, want := range []string{"secrets.txt, target/x.rs", "gen.rt, src/made.rt", "web/[id].txt"} {
		if !strings.Contains(notes, want) {
			t.Errorf("no %q in %s", want, notes)
		}
	}
}

func TestSourcesLeaveOutWhatBazelWouldObey(t *testing.T) {
	t.Parallel()

	dir := repo(t, map[string]string{
		rootBuild:       rootLib,
		".bazelignore":  "x\n",
		".bazelversion": "8.0.0\n",
		"tools/bazel":   "#!/bin/sh\n",
	})

	got := paths(t, dir)
	if !slices.Equal(got, []string{rootBuild}) {
		t.Errorf("sources %v", got)
	}

	notes := strings.Join(pack.Notes(dir), "\n")
	if !strings.Contains(notes, "tools/bazel") {
		t.Errorf("notes %q", notes)
	}
}

func TestSourcesLeaveOutTheTopUserBazelrc(t *testing.T) {
	t.Parallel()

	for _, ignore := range []string{"", "/user.bazelrc\n"} {
		dir := repo(t, map[string]string{
			".gitignore":       ignore,
			rootBuild:          rootLib,
			"user.bazelrc":     "common --override_module=rattle=/home/x\n",
			"sub/user.bazelrc": "",
		})

		got := paths(t, dir)
		if !slices.Equal(got, []string{rootBuild, "sub/user.bazelrc"}) {
			t.Errorf("ignore %q: sources %v", ignore, got)
		}

		notes := strings.Join(pack.Notes(dir), "\n")
		if !strings.Contains(notes, "left user.bazelrc out of the archive") ||
			strings.Contains(notes, "git ignores") {
			t.Errorf("ignore %q: notes %q", ignore, notes)
		}
	}
}

const bazelLock = "MODULE.bazel.lock"

func TestSourcesLeaveOutTheLockFileUnlessGitTracksIt(t *testing.T) {
	t.Parallel()

	dir := repo(t, map[string]string{rootBuild: rootLib, bazelLock: "{}"})
	if got := paths(t, dir); !slices.Equal(got, []string{rootBuild}) {
		t.Errorf("untracked: %v", got)
	}

	if notes := pack.Notes(dir); len(notes) != 0 {
		t.Errorf("notes %q", notes)
	}

	_, err := pack.Git(t.Context(), dir, "add", bazelLock)
	if err != nil {
		t.Fatal(err)
	}

	if got := paths(t, dir); !slices.Equal(got, []string{rootBuild, bazelLock}) {
		t.Errorf("tracked: %v", got)
	}
}

func TestSourcesLeaveOutTheLockFileWithoutARepository(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	for name, text := range map[string]string{rootBuild: rootLib, bazelLock: "{}"} {
		err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	if got := paths(t, dir); !slices.Equal(got, []string{rootBuild}) {
		t.Error(got)
	}
}

func TestSourcesNameAFileTheBuildNeedsAndCannotHold(t *testing.T) {
	t.Parallel()

	_, err := pack.Sources(
		repo(t, map[string]string{rootBuild: rootLib, "src/a b.rt": "x"}),
	)
	if !errors.Is(err, archive.CodeBadPath) || !strings.Contains(err.Error(), "src/a b.rt") {
		t.Errorf("got %v", err)
	}
}
