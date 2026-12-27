package claims_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func nestedWarnings(t *testing.T, files map[string]string) []string {
	t.Helper()

	return slices.DeleteFunc(claims.Check(tree(t, files)).Warnings, func(warning string) bool {
		return !strings.Contains(warning, "MODULE.bazel of")
	})
}

func nestedModules(files map[string]string, lib string, folders ...string) map[string]string {
	for _, folder := range folders {
		files[folder+"/"+moduleBazel] = ""
		files[folder+"/"+buildFileName] = lib
		files[folder+"/src/lib.rt"] = "x"
	}

	return files
}

func rooted() map[string]string {
	return map[string]string{
		moduleBazel: "", buildFileName: rulesLoad + lib1("top"), "src/lib.rt": "x",
	}
}

func TestANestedModuleIsNamedOnce(t *testing.T) {
	t.Parallel()

	files := nestedModules(rooted(), rulesLoad+lib1("a"), "packages/a")
	files["packages/a/more/"+buildFileName] = rulesLoad + lib1("b")

	want := "the libraries in packages/a are uploaded with this package but get no proofs here, " +
		"since it has a MODULE.bazel of its own: to claim them, run rtly init in packages/a " +
		"and publish it as its own package"
	if got := nestedWarnings(t, files); !slices.Equal(got, []string{want}) {
		t.Errorf("got %q", got)
	}
}

func TestNestedSamplesAndUnprovedLibrariesStayQuiet(t *testing.T) {
	t.Parallel()

	files := nestedModules(rooted(), rulesLoad+lib1("a"), "examples/a", "tests/b")
	nestedModules(files, rulesLoad+"rattle_library(name = \"c\", proved = False)\n", "packages/c")
	nestedModules(files, "", "packages/d")

	for _, warning := range nestedWarnings(t, files) {
		if !strings.Contains(warning, "proved = False") {
			t.Errorf("said %q", warning)
		}
	}
}

func TestOnlyThreeNestedModulesAreNamed(t *testing.T) {
	t.Parallel()

	got := nestedWarnings(t, nestedModules(rooted(), rulesLoad+lib1("a"), "e", "d", "c", "b", "a"))
	if len(got) != 4 || !strings.Contains(got[0], "in a are uploaded") ||
		!strings.HasPrefix(got[3], "2 more folders") {
		t.Errorf("got %q", got)
	}
}

func TestNestedModulesAloneAreSaidOnce(t *testing.T) {
	t.Parallel()

	files := nestedModules(map[string]string{}, rulesLoad+lib1("a"), "a", "b")
	if got := nestedWarnings(t, files); len(got) != 1 {
		t.Errorf("got %q", got)
	}
}
