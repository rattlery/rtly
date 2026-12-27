package claims_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func TestCheckNamesTheCrateNameForADashedLibrary(t *testing.T) {
	t.Parallel()

	got := claims.Check(
		tree(t, map[string]string{buildFileName: lib1("my-lib"), srcLib: "x"}),
	)

	if !slices.ContainsFunc(got.Warnings, func(warning string) bool {
		return strings.HasPrefix(warning, "//:my-lib: ") &&
			strings.HasSuffix(warning, "set name to my_lib")
	}) {
		t.Errorf("warnings = %q", got.Warnings)
	}
}

func TestTheDashWarningReadsTheCrateNameAsFarAsItCan(t *testing.T) {
	t.Parallel()

	for rule, want := range map[string]string{
		"N = \"my_lib\"\nrattle_library(name = \"my-lib\", crate_name = N)\n": "",
		"rattle_library(name = \"a\", crate_name = \"my-lib\")\n":             "remove crate_name and set name to my_lib",
	} {
		got := claims.Check(
			tree(t, map[string]string{buildFileName: rulesLoad + rule, srcLib: "x"}),
		)

		said := strings.Join(got.Warnings, "\n")
		dashed := strings.Contains(said, "no dash in a crate name")

		if dashed != (want != "") || !strings.Contains(said, want) {
			t.Errorf("%q: warnings = %q", rule, got.Warnings)
		}
	}
}
