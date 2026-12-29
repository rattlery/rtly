package claims_test

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func TestAbsentPackagesAreTheOnesWithoutABuildFile(t *testing.T) {
	t.Parallel()

	dir := tree(t, map[string]string{
		moduleBazel: "",
		"lib/BUILD": "",
		"door/x.rt": "",
		"main/BUILD": `load("//tools:defs.bzl", "x")
# "//commented/out"
x(deps = ["//lib", "//door:door", "//gone/...", "@rattle//library/std"],
  visibility = ["//visibility:public", "//nobody:__pkg__"])`,
	})

	got := strings.Join(claims.AbsentPackages(dir), "\n")
	want := `"main/BUILD" names //tools, which is not a package in this folder` + "\n" +
		`"main/BUILD" names //door, which is not a package in this folder`

	if got != want {
		t.Fatal(got)
	}
}
