package main

import (
	"path/filepath"
	"testing"
)

func refusedOverride(t *testing.T, args ...string) string {
	t.Helper()

	before := read(t, moduleFile)

	code, out, errText := runCLI(t, append([]string{cmdOverride}, args...)...)
	if code == exitOK {
		t.Fatal(args, out, errText)
	}

	if got := read(t, moduleFile); got != before {
		t.Fatalf("%q", got)
	}

	return out + errText
}

func TestOverrideLeavesABlockWithoutItsEndLine(t *testing.T) {
	own := newSiblings(t)
	t.Chdir(appDir)

	block := "# rtly override " + siblingName + "\nbazel_dep(name = \"zbase\")\n" +
		"local_path_override(module_name = \"zbase\", path = \"../zbase\")\n"
	mine := "bazel_dep(name = \"mine\", version = \"1\")\n"
	other := "# rtly override github.com/acme/other\n# rtly override end\n"

	for _, rest := range []string{mine, mine + other, mine + "# rtly override end\n"} {
		put(t, moduleFile, own+block+rest)
		said(t, refusedOverride(t, flagRemove, siblingName), "line 5 of MODULE.bazel")
		said(
			t,
			refusedOverride(t, siblingName, filepath.Join("..", base)),
			"line 5 of MODULE.bazel",
		)
	}
}

func TestOverrideLeavesAModuleTheUserOverrides(t *testing.T) {
	own := newSiblings(t)
	t.Chdir(appDir)
	put(t, moduleFile, own+"git_override(module_name = \"zbase\", remote = \"r\")\n")

	said(t, refusedOverride(t, siblingName, filepath.Join("..", base)),
		"already has a git_override of zbase", "nothing was changed")
}

func TestOverrideAgainRefusesAnotherPackagesFolder(t *testing.T) {
	newSiblings(t)
	t.Chdir(appDir)
	mustRun(t, cmdOverride, siblingName, filepath.Join("..", base))

	wrong := filepath.Join("..", "wrong")
	put(
		t,
		filepath.Join(wrong, "rattlery.json"),
		`{"name": "github.com/acme/wrong", "version": "1.0.0"}`,
	)
	put(t, filepath.Join(wrong, moduleFile), "module(name = \"wrong\")\n")

	said(t, refusedOverride(t, siblingName, wrong), "github.com/acme/wrong", siblingName)
}

//nolint:paralleltest // shared stdout
func TestHelpSaysWhatAToThatCannotBeDoneLeaves(t *testing.T) {
	has(t, mustRun(t, "help", cmdAdd), "still adds the package and exits 1")
}
