package bazel_test

import (
	"slices"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

func TestReadModuleSeesAnOverrideAfterAContinuedString(t *testing.T) {
	t.Parallel()

	for _, end := range []string{"\n", "\r\n"} {
		got := bazel.ReadModule(
			"x = \"\\" + end + "\"; archive_override(module_name = \"rules_cc\")",
		)
		if !slices.Equal(got.Overrides, []string{"rules_cc"}) {
			t.Errorf("%q %v", end, got.Overrides)
		}
	}
}

func TestReadModuleIsUnsureOfALoneCR(t *testing.T) {
	t.Parallel()

	lone := bazel.ReadModule("# c\rarchive_override(module_name = \"rattle\")\n")
	pairs := bazel.ReadModule("# c\r\nx = 1\r\n")

	if !slices.Contains(lone.Overrides, "") || len(pairs.Overrides) != 0 {
		t.Fatal(lone.Overrides, pairs.Overrides)
	}
}

func TestReadModuleTakesSpaceBeforeTheBracket(t *testing.T) {
	t.Parallel()

	got := bazel.ReadModule("bazel_dep (name = \"a\")\nbazel_dep\n(name = \"b\")\n" +
		"my_bazel_dep (name = \"c\")\n")
	if !slices.Equal(got.Deps, []bazel.Dep{
		{Name: "a", Version: "", Repo: ""},
		{Name: "b", Version: "", Repo: ""},
	}) {
		t.Fatal(got.Deps)
	}
}
