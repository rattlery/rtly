package bazel_test

import (
	"testing"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/bazel"
)

func TestRepoNamesTakeRepositoryRules(t *testing.T) {
	t.Parallel()

	const coil = "github.com/acme/coil"

	dir := project(
		t,
		`git_repository = use_repo_rule("@bazel_tools//tools/build_defs/repo:git.bzl", "git_repository")`+"\n"+
			`git_repository(name = "coil", remote = "https://github.com/acme/coil.git")`+"\n",
		"",
	)
	put(t, dir, "BUILD.bazel", `x(deps = ["@coil//:coil"])`)

	got := bazel.RepoNames(dir, []manifest.Dep{{Name: coil, Version: "", Manifest: ""}})
	if got["coil"] != coil {
		t.Error(got)
	}
}
