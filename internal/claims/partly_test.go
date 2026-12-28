package claims_test

import (
	"context"
	"slices"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

const (
	frontLogic = `, logic = "@rattle//compiler:front_logic"`
	partlyLine = "Partly proved. Proved: holdout. Not proved: learning."
)

const (
	buildFileName = "BUILD.bazel"
	srcLib        = "src/lib.rt"
)

func partlyProved() map[string]string {
	return map[string]string{
		moduleBazel:           override,
		buildFileName:         library(`name = "learning", proved = False, deps = ["//holdout"]`),
		srcLib:                source,
		"holdout/BUILD.bazel": library(`name = "holdout"` + frontLogic),
		"holdout/src/lib.rt":  source,
		rattleBinary:          compiler,
	}
}

func TestPartlyProvedIsSaidByInitAndClaims(t *testing.T) {
	t.Parallel()

	dir := tree(t, partlyProved())

	if got := claims.Check(dir); len(got.Blockers) != 0 {
		t.Fatalf("blockers %v", got.Blockers)
	}

	unbuilt := []string{"Still to be proved: holdout. Not proved: learning."}
	if got := claims.Detect(dir); !slices.Equal(got, unbuilt) {
		t.Errorf("detected %q", got)
	}

	report, err := claims.GatherBazel(t.Context(), dir,
		func(context.Context, string, ...string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Contains(report.Libraries, "learning: not proved (proved = False)") {
		t.Errorf("libraries %q", report.Libraries)
	}

	if got := claims.ProvedParts(report.Claims); got != partlyLine {
		t.Errorf("parts %q", got)
	}
}

func TestProvedPartsOfUnbuiltAndWholeClaims(t *testing.T) {
	t.Parallel()

	for raw, want := range map[string]string{
		`{"properties":[{"name":"a","status":"proved"}],"unproved_modules":[]}`: "",
		`{"properties":[{"name":"a","status":"assumed","covers":"lib"}],` +
			`"unproved_modules":["io"]}`: "Not proved: io.",
	} {
		if got := claims.ProvedParts([]byte(raw)); got != want {
			t.Errorf("%s: %q", raw, got)
		}
	}
}
