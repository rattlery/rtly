package main

import (
	"strings"
	"testing"
)

func TestInitCIInASubfolderSaysPlainTagsDoNothing(t *testing.T) {
	t.Chdir(t.TempDir())
	git(t, "init", "-q")
	mustRun(t, cmdNew, "github.com/acme/widgets")
	t.Chdir("widgets")

	hash := "sha256:" + strings.Repeat("a", 64)
	note := "does not publish this folder"
	lacks(t, mustRun(t, cmdInit, "--ci", flagToolchain, hash), note)

	git(t, "tag", "--no-sign", "v1.2.3", git(t, "commit-tree", "-m", "x", git(t, "write-tree")))
	has(t, mustRun(t, cmdInit, "--ci", flagToolchain, hash),
		"A tag such as v1.2.3 does not publish this folder. Its tags start with widgets-v.")
}
