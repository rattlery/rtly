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
	gitIgnore = ".gitignore"
	srcA      = "src/a.rt"
	srcB      = "src/b.rt"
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
		gitIgnore:      "secrets.txt\ntarget/\ngen.rt\nsrc/made.rt\n",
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
			gitIgnore:          ignore,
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

func TestSourcesLeaveOutWhatANestedRepositoryIgnores(t *testing.T) {
	t.Parallel()

	dir := repo(t, map[string]string{
		rootBuild:         rootLib,
		"vend/.gitignore": "key.env\nout/\n",
		"vend/key.env":    "k",
		"vend/out/x.rs":   "x",
		"vend/keep.rs":    "r",
	})

	_, err := pack.Git(t.Context(), dir, "-C", "vend", "init", "-q")
	if err != nil {
		t.Fatal(err)
	}

	got := paths(t, dir)
	if !slices.Equal(got, []string{rootBuild, "vend/keep.rs"}) {
		t.Errorf("sources %v", got)
	}

	notes := strings.Join(pack.Notes(dir), "\n")
	if !strings.Contains(notes, "since git ignores them: vend/key.env, vend/out/x.rs") {
		t.Errorf("notes %s", notes)
	}
}

//nolint:paralleltest // t.Setenv
func TestANestedRepositoryCostsOneGitStart(t *testing.T) {
	starts := func(dir string) int {
		trace := filepath.Join(t.TempDir(), "trace")
		t.Setenv("GIT_TRACE2_EVENT", trace)

		paths(t, dir)

		raw, err := os.ReadFile(trace) //nolint:gosec // this test's own file
		if err != nil {
			t.Fatal(err)
		}

		t.Setenv("GIT_TRACE2_EVENT", "")

		return strings.Count(string(raw), `"event":"start"`)
	}

	dir := repo(t, map[string]string{rootBuild: rootLib, "a/x": "x", "b/x": "x"})
	plain := starts(dir)

	for _, nested := range []string{"a", "b"} {
		_, err := pack.Git(t.Context(), dir, "-C", nested, "init", "-q")
		if err != nil {
			t.Fatal(err)
		}
	}

	if got := starts(dir); plain != 1 || got != plain+2 {
		t.Errorf("%d starts, then %d with two nested repositories", plain, got)
	}
}

func TestNotesSayWhenGitCannotSayWhatIsIgnored(t *testing.T) {
	t.Parallel()

	const kept = "secret"

	dir := repo(t, map[string]string{
		gitIgnore:        "key.pem\ntoken.txt\n# deep\n*.env\nlocal/\n",
		rootBuild:        rootLib,
		"key.pem":        kept,
		"token.txt":      kept,
		"deep/prod.env":  kept,
		"deep/local/a.x": kept,
		"keep.rs":        "r",
	})

	err := os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[broken\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	wantUnread(
		t,
		dir,
		"bad config",
		"private keys and would be published: key.pem",
		".gitignore names these, so they would be published: deep/local/a.x, deep/prod.env, token.txt. To leave",
	)
}

func TestNotesNameOnlyWhatGitWouldIgnore(t *testing.T) {
	t.Parallel()

	dir := repo(t, map[string]string{
		gitIgnore:       "/token.txt\n*.env\n!keep.env\n",
		rootBuild:       rootLib,
		"token.txt":     "secret",
		"sub/token.txt": "r",
		"keep.env":      "r",
		"prod.env":      "secret",
	})

	err := os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[broken\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	wantUnread(t, dir, "so they would be published: prod.env, token.txt. To leave")
}

//nolint:paralleltest // t.Setenv
func TestNotesNameIgnoredFilesWhenTheUsersGitConfigIsBroken(t *testing.T) {
	dir := repo(t, map[string]string{
		gitIgnore:   "token.txt\n",
		rootBuild:   rootLib,
		"token.txt": "secret",
	})
	broken := filepath.Join(t.TempDir(), "gitconfig")

	err := os.WriteFile(broken, []byte("[broken\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("GIT_CONFIG_GLOBAL", broken)
	wantUnread(t, dir, "bad config", "so they would be published: token.txt. To leave")
}

func TestNotesSayWhenARepositoryHasNoGit(t *testing.T) {
	dir := repo(t, map[string]string{rootBuild: rootLib})
	bare := t.TempDir()

	err := os.WriteFile(filepath.Join(bare, rootBuild), []byte(rootLib), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", "")
	wantUnread(t, dir, "executable file not found")

	if notes := pack.Notes(bare); len(notes) != 0 {
		t.Errorf("notes %q", notes)
	}
}

func wantUnread(t *testing.T, dir string, wants ...string) {
	t.Helper()

	notes := pack.Notes(dir)
	if len(notes) != 1 {
		t.Fatalf("notes %q", notes)
	}

	for _, want := range append(wants, "could not be left out of the archive") {
		if !strings.Contains(notes[0], want) {
			t.Errorf("no %q in %s", want, notes[0])
		}
	}
}
