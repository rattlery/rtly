package claims_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/claims"
)

const saidUnproved = "no proofs are claimed, since every library that can be claimed " +
	"sets proved = False"

func TestOnlyUnprovedLibrariesWarnAndGoOutWithoutClaims(t *testing.T) {
	t.Parallel()

	unproved := func(name string) string {
		return "rattle_library(name = \"" + name + "\", proved = False)\n"
	}

	for name, files := range map[string]map[string]string{
		"one": {buildFileName: library(`name = "one", proved = False`), srcLib: source},
		"several folders": {
			"c/BUILD.bazel": library(`name = "c", proved = False`),
			"c/src/lib.rt":  source,
			dBuild:          library(`name = "d", proved = False`),
			dLib:            source,
		},
		"several in one folder": {
			buildFileName: rulesLoad + unproved("e") + unproved("f"),
			srcLib:        source,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			files[moduleBazel], files[rattleBinary] = override, compiler
			warnsAndClaimsNothing(t, tree(t, files))
		})
	}
}

func warnsAndClaimsNothing(t *testing.T, dir string) {
	t.Helper()

	ready := claims.Check(dir)
	if len(ready.Blockers) != 0 || !slices.Contains(ready.Warnings, saidUnproved) {
		t.Errorf("dry run: blockers %v, warnings %q", ready.Blockers, ready.Warnings)
	}

	if got := claims.Warnings(dir); !slices.Contains(got, saidUnproved) {
		t.Errorf("pack warnings %q", got)
	}

	packed, err := claims.FromSource(dir, "sha256:"+strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}

	built := 0

	report, err := claims.GatherBazel(t.Context(), dir,
		func(context.Context, string, ...string) error {
			built++

			return nil
		})
	if err != nil {
		t.Fatal(err)
	}

	if built == 0 || !slices.Contains(report.Warnings, saidUnproved) || len(report.Libraries) != 0 {
		t.Errorf("publish: %d builds, warnings %q, libraries %q",
			built, report.Warnings, report.Libraries)
	}

	noProperties(t, packed)
	noProperties(t, report.Claims)
}

func noProperties(t *testing.T, raw []byte) {
	t.Helper()

	var got core.Claims

	err := json.Unmarshal(raw, &got)
	if err != nil || len(got.Properties) != 0 {
		t.Errorf("claims %s: %v", raw, err)
	}
}

func TestAnUnprovedLibraryBesideARefusedOneIsStillBuilt(t *testing.T) {
	t.Parallel()

	_, calls, err := packed(t, map[string]string{
		"c/BUILD.bazel": library(`name = "c", proved = False`),
		"c/src/lib.rt":  source,
		dBuild:          library(`name = "d", deps = ["//nowhere:x"]`),
		dLib:            source,
	})

	if err != nil || !slices.Contains(calls, "build //c:c //d:d") {
		t.Errorf("%v, builds %q", err, calls)
	}
}
