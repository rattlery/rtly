package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestOverrideSaysAFolderThatIsNotThePackage(t *testing.T) {
	const pkg = "github.com/acme/widgets"

	other, empty, own := t.TempDir(), t.TempDir(), t.TempDir()
	put(t, filepath.Join(other, moduleFile), "module(name = \"gadgets\")\n")
	put(t, filepath.Join(own, moduleFile), "module(name = \"widgets\")\n")
	t.Chdir(t.TempDir())
	put(t, moduleFile, "module(name = \"app\")\n")

	for folder, want := range map[string]string{
		other: "holds the module gadgets, which does not look like " + pkg,
		empty: "holds no MODULE.bazel, rattlery.json or BUILD file",
		own:   "",
	} {
		out := mustRun(t, cmdOverride, pkg, folder)
		if want == "" && strings.Contains(out, " holds ") || !strings.Contains(out, want) {
			t.Error(out)
		}

		if !strings.Contains(out, "run rtly override --remove "+pkg) {
			t.Error(out)
		}
	}
}
