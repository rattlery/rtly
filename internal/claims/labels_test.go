package claims_test

import (
	"slices"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func TestDeclaredReadsRealLibrariesOnly(t *testing.T) {
	t.Parallel()

	const one = "one"

	const load = "load(\"@rattle//bazel:rules.bzl\", \"rattle_library\")\n"

	for source, want := range map[string][]string{
		"rattle_library(name = \"one\")\n":                                                 {one},
		"# rattle_library(name = \"ghost\")\nrattle_library(name = 'one')\n":               {one},
		"\"\"\"\nrattle_library(name = \"ghost\")\n\"\"\"\nrattle_library(name = \"one\")": {one},
		"rattle_library(srcs = glob([\"*.rt\"]), name = \"one\")":                          {one},
		"rattle_library(\n    # (\n    name = \"one\",\n)":                                 {one},
		"rattle_library (name = \"one\")\nrattle_library(name = \"two\")":                  {one, "two"},
		"rattle_library(name = \"x\" + \"y\")\nrattle_library(name = \"two\")":             {"", "two"},
		"rule = rattle_library\nrule(name = \"one\")":                                      {one},
		"rattle_test(name = \"rattle_library\")":                                           nil,
	} {
		got, err := claims.Declared(tree(t, map[string]string{"BUILD.bazel": load + source}))
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%q: %q, not %q: %v", source, got, want, err)
		}
	}
}
