package claims_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func TestARtlyLineWithNoToolchainSaysOneThing(t *testing.T) {
	t.Setenv("RATTLE_HOME", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())

	got := claims.Check(tree(t, map[string]string{
		moduleBazel:   moduleWith(claims.Link),
		"BUILD.bazel": library(`name = "one"`),
	}))

	if len(got.Blockers) == 0 || !errors.Is(got.Blockers[0], claims.ErrNoToolchain) ||
		!claims.OwnLineGone(got.Blockers[0]) || !claims.NoToolchain(got.Blockers[0]) {
		t.Fatal(got.Blockers)
	}

	said := got.Blockers[0].Error()
	if !strings.Contains(said, "MODULE.bazel line 2 names") ||
		strings.Contains(said, "no local_path_override") {
		t.Fatal(said)
	}
}
