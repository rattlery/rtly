package main

import (
	"os"
	"strings"
	"testing"
)

const plainNote = "does not start rtly's workflow"

func plainTagRepo(t *testing.T, name string) string {
	t.Helper()
	t.Chdir(t.TempDir())
	git(t, "init", "-q")
	mustRun(t, cmdNew, name)

	return "sha256:" + strings.Repeat("a", 64)
}

func tagPlain(t *testing.T) {
	t.Helper()
	git(t, "tag", "--no-sign", "v1.2.3", git(t, "commit-tree", "-m", "x", git(t, "write-tree")))
}

func TestInitCIInASubfolderSaysPlainTagsDoNothing(t *testing.T) {
	hash := plainTagRepo(t, "github.com/acme/widgets")
	t.Chdir("widgets")
	lacks(t, mustRun(t, cmdInit, "--ci", flagToolchain, hash), plainNote)

	tagPlain(t)
	has(t, mustRun(t, cmdInit, "--ci", flagToolchain, hash),
		"A tag such as v1.2.3 does not start rtly's workflow for this folder. "+
			"Its tags look like widgets-v1.2.3 or widgets-1.2.3.")
}

func TestInitCINamesTheGivenFolderInThePlainTagNote(t *testing.T) { //nolint:paralleltest // t.Chdir
	hash := plainTagRepo(t, "github.com/acme/widgets")
	tagPlain(t)
	has(t, mustRun(t, cmdInit, "--ci", flagToolchain, hash, "widgets"),
		"does not start rtly's workflow for widgets.")
}

func TestInitCIBesideOwnWorkflowSpeaksOfRtlys(t *testing.T) { //nolint:paralleltest // t.Chdir
	hash := plainTagRepo(t, "github.com/acme/widgets")
	put(
		t,
		".github/workflows/release.yml",
		"on:\n  push:\n    tags: [\"v*\"]\njobs:\n  p:\n    steps:\n      - run: rtly publish --yes widgets\n",
	)
	tagPlain(t)

	out := mustRun(t, cmdInit, "--ci", flagToolchain, hash, "widgets")
	has(t, out, plainNote)
	lacks(t, out, "does not publish")
}

func TestInitCIWithoutAGitLabPrefixTakesPlainTags(t *testing.T) { //nolint:paralleltest // t.Chdir
	hash := plainTagRepo(t, "gitlab.com/acme/widgets")
	mustRun(t, cmdInit, "--ci", flagToolchain, hash, "widgets")

	raw, err := os.ReadFile(".gitlab-ci.yml")
	if err != nil {
		t.Fatal(err)
	}

	has(t, string(raw), "\n      prefix: widgets-")
	put(t, ".gitlab-ci.yml", strings.Replace(string(raw), "\n      prefix: widgets-", "", 1))
	tagPlain(t)

	out := mustRun(t, cmdInit, "--ci", flagToolchain, hash, "widgets")
	has(t, out, "push the tag v0.1.0 ")
	lacks(t, out, plainNote)
	lacks(t, out, "widgets-v")
}
