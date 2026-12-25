package bazel_test

import (
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

func TestReadModuleIsNotFooledByTextThatLooksLikeModule(t *testing.T) {
	t.Parallel()

	const right = "right"

	for text, want := range map[string]string{
		"x = \"module(name = 'wrong')\"\nmodule(name = \"right\")\n":  right,
		"module(\n  version = \"f()\", # )\n  name = \"right\",\n)\n": right,
		"module (compatibility_level = int(\"1\"), name='right')":     right,
		"ext.module(name = \"wrong\")\n":                              "",
		"# module(name = \"wrong\")\n":                                "",
	} {
		if got := bazel.ReadModule(text).Repo; got != want {
			t.Errorf("%q: %q", text, got)
		}
	}
}

func TestRenamedKeepsTheOldNameAsRepoName(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]string{
		"x = \"module(\"\nmodule(name = \"a\")\n": "x = \"module(\"\n" +
			"module(name = \"m\", repo_name = \"a\")\n",
		"module(version = str(1), name = \"a\")": "module(version = str(1), name = \"m\", " +
			"repo_name = \"a\")",
		"module(name = \"a\", repo_name = \"b\")": "module(name = \"m\", repo_name = \"b\")",
		"module(version = \"1\")":                 "module(name = \"m\", version = \"1\")",
		"# module(\n":                             "module(name = \"m\")\n# module(\n",
		"module(\n    name = \"a\",\n    version = \"1\", # v\n)": "module(\n    name = \"m\",\n" +
			"    version = \"1\", repo_name = \"a\", # v\n)",
	} {
		if got := bazel.RenameModule(text, "m"); got != want {
			t.Errorf("%q: %q", text, got)
		}
	}
}
