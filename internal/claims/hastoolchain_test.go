package claims_test

import (
	"path"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

const (
	bareModule  = "module(name = \"w\")\nbazel_dep(name = \"rattle\")\n"
	rattleTree  = "module(name = \"rattle\")\n"
	ownOverride = bareModule + "local_path_override(module_name = \"rattle\", path = \"own\")\n"
)

func TestHasToolchainAgreesWithTheHashOfACheck(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	t.Setenv("PATH", t.TempDir())

	env := tree(t, map[string]string{
		path.Join("rattle", moduleBazel): rattleTree, path.Join("rattle/build", compiler): compiler,
	})

	for name, one := range map[string]struct {
		files map[string]string
		home  string
		want  bool
	}{
		"nothing":     {files: map[string]string{moduleBazel: bareModule}, home: "", want: false},
		"RATTLE_HOME": {files: map[string]string{moduleBazel: bareModule}, home: env, want: true},
		"own override": {files: map[string]string{
			moduleBazel: ownOverride, "own/build/rattle": compiler,
		}, home: "", want: true},
		"empty override": {files: map[string]string{moduleBazel: ownOverride}, home: "", want: false},
	} {
		t.Setenv("RATTLE_HOME", one.home)

		one.files["BUILD.bazel"] = buildFile
		dir := tree(t, one.files)

		_, err := claims.Toolchain(dir)
		if got := claims.HasToolchain(dir); got != one.want || (err == nil) != one.want {
			t.Error(name, got, err)
		}
	}
}
