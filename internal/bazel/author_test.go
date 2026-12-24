package bazel_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

func TestReadModuleSeesEveryOverride(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]string{
		`git_override (module_name = "coil", remote = "r")`:           "coil",
		"git_override\n(\n  remote = f(1),\n  module_name='coil',\n)": "coil",
		`o = git_override`:                              "",
		`git_override(module_name = "rattle" + "x")`:    "",
		`git_override(**{"module_name": "rattle"})`:     "",
		`override_repo (ext, "cc")`:                     "",
		`include ("//:gone.MODULE.bazel")`:              "",
		`include("@other//:x.MODULE.bazel")`:            "",
		`archive_override(urls = [x(module_name="a")])`: "",
	} {
		dir := t.TempDir()

		err := os.WriteFile(filepath.Join(dir, "MODULE.bazel"), []byte(text), 0o600)
		if err != nil {
			t.Fatal(err)
		}

		got := bazel.ReadModule(bazel.WholeModule(dir)).Overrides
		if !slices.Equal(got, []string{want}) {
			t.Error(text, got)
		}
	}

	got := bazel.ReadModule(`# git_override(module_name = "a")
x = "git_override (use_extension"
ext.include(name = "a")
`)
	if len(got.Overrides) != 0 || got.Extends {
		t.Fatal(got)
	}
}
