package claims_test

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

const (
	dBuild = "d/BUILD.bazel"
	dLib   = "d/src/lib.rt"

	axumBuild = rulesLoad + `
rattle_library(
    name = "axum",
    const_eval = True,
    unproved_tests = ["tests"],
    deps = ["//core:axum_core"],
)

rattle_test(name = "axum_test", const_eval = True, shard_count = 2, size = "small", crate = ":axum", proved = False)

rattle_library(
    name = "out_of_files",
    const_eval = True,
    root = "tests/out_of_files.rt",
    srcs = ["tests/out_of_files.rt"],
    proved = False,
    deps = [":axum"],
)

rattle_library(name = "axum_unproved", const_eval = True, proved = False, deps = ["//core:axum_core"])
`
	coreBuild = rulesLoad + `
rattle_library(name = "axum_core", const_eval = True, unproved_tests = ["form-tests"])

rattle_test(name = "axum_core_test", const_eval = True, shard_count = 2, crate = ":axum_core", proved = False)
`
)

func packed(t *testing.T, files map[string]string) (claims.Report, []string, error) {
	t.Helper()

	files[moduleBazel], files[rattleBinary] = override, compiler

	var calls []string

	got, err := claims.GatherBazel(t.Context(), filepath.Clean(tree(t, files)),
		func(_ context.Context, _ string, args ...string) error {
			calls = append(calls, strings.Join(args, " "))

			return nil
		})
	if err != nil {
		return got, calls, fmt.Errorf("gather: %w", err)
	}

	return got, calls, nil
}

func TestSeveralLibrariesThatCannotBeCheckedArePackedWithoutClaims(t *testing.T) {
	t.Parallel()

	got, calls, err := packed(t, map[string]string{
		"refused/BUILD.bazel": rulesLoad + "[\n    rattle_library(name = app, tags = [\"manual\"])\n" +
			"    for app in [\"good\"]\n]\n",
		buildFileName:           axumBuild,
		srcLib:                  source,
		"tests/out_of_files.rt": source,
		"core/BUILD.bazel":      coreBuild,
		"core/src/lib.rt":       source,
	})
	why := strings.Join(got.Warnings, " ")

	if err != nil || !strings.Contains(string(got.Claims), `"properties":[]`) ||
		!strings.Contains(why, "axum, out_of_files, axum_unproved, axum_core, those in refused") ||
		!strings.Contains(why, "a test of axum") {
		t.Fatalf("%v, warnings %q, claims %s", err, why, got.Claims)
	}

	all := "build //:axum //:out_of_files //:axum_unproved //core:axum_core"
	if !slices.Contains(calls, all) {
		t.Errorf("not every library is built: %q", calls)
	}
}

func TestOfTwoLibrariesTheFineOneIsClaimed(t *testing.T) {
	t.Parallel()

	got, _, err := packed(t, map[string]string{
		buildFileName: rulesLoad + "rattle_library(name = \"good\")\n" +
			"rattle_library(name = \"bad\", root = \"other/lib.rt\")\n",
		srcLib: source, "other/lib.rt": source,
	})
	why := strings.Join(got.Warnings, " ")

	if err != nil || !strings.Contains(string(got.Claims), "shared") ||
		strings.Contains(
			string(got.Claims),
			"bad",
		) || !strings.Contains(why, `"bad" is not claimed`) {
		t.Fatalf("%v, warnings %q, claims %s", err, why, got.Claims)
	}
}

func TestSeveralLibrariesInAHostileFileClaimNothing(t *testing.T) {
	t.Parallel()

	test := "rattle_test(name = \"t\", shard_count = 2, crate = \":a\")\n"
	library := "rattle_library(name = \"a\", const_eval = True)\n"

	for name, rest := range map[string]string{
		"a setting":       "rattle_library(name = \"b\", proves_on_build = False)\n",
		"a same name":     "rattle_library(name = \"a\", proved = False)\n",
		"a bad name":      "rattle_library(name = \"b c\", proved = False)\n",
		"a computed name": "[rattle_library(name = n) for n in [\"b\"]]\n",
		"a macro":         "load(\"//:m.bzl\", \"m\")\nm(name = \"b\")\n",
	} {
		got, _, err := packed(t, map[string]string{
			buildFileName: rulesLoad + library + test + rest, srcLib: source,
		})
		if err == nil {
			t.Errorf("%s: packed, warnings %q", name, got.Warnings)
		}
	}
}

func TestAHostileLibraryNameIsCleanedInTheWarning(t *testing.T) {
	t.Parallel()

	got, _, err := packed(t, map[string]string{
		buildFileName: library("name = \"evil\x1b[2Jname\""),
		srcLib:        source,
		dBuild: rulesLoad + "[\n    rattle_library(name = n, tags = [\"manual\"])\n" +
			"    for n in [\"good\"]\n]\n",
		dLib: source,
	})
	why := strings.Join(got.Warnings, " ")

	if err != nil || !strings.Contains(why, "libraries evil[2Jname, those in d") ||
		strings.Contains(why, "\x1b[2Jname") {
		t.Fatalf("%v, warnings %q", err, why)
	}
}
