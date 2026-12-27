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
		tree(t, map[string]string{"BUILD.bazel": lib1("my-lib"), "src/lib.rt": "x"}),
	)

	if !slices.ContainsFunc(got.Warnings, func(warning string) bool {
		return strings.HasPrefix(warning, "//:my-lib: ") &&
			strings.HasSuffix(warning, "set name to my_lib")
	}) {
		t.Errorf("warnings = %q", got.Warnings)
	}
}
