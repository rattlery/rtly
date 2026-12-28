package claims_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func TestUnclaimedNamesWhatStopsTheClaims(t *testing.T) {
	t.Parallel()

	for want, files := range map[string]map[string]string{
		"since this folder has no MODULE.bazel": {"src/lib.rs": "x"},
		"no BUILD file declares":                {moduleBazel: "", "src/lib.rs": "x"},
		"add MODULE.bazel and a BUILD.bazel that declares one": {
			"antt-project.json": "{}", "src/Lib.antt": "x",
		},
		"and rtly does not read rattlex_library": {
			buildFileName: "rattlex_library(name = \"j\")\n", "src/j.rt": "x",
			"examples/consumer/MODULE.bazel": "", "examples/consumer/main.rt": "x",
		},
		"a separate package: alpha, beta. Run rtly init in each": {
			"alpha/MODULE.bazel": "", "alpha/BUILD.bazel": lib1("alpha"), "alpha/src/lib.rt": "x",
			"beta/MODULE.bazel": "", "beta/BUILD.bazel": lib1("beta"), "beta/src/lib.rt": "x",
		},
		"": {"low/BUILD.bazel": lib1("low"), "low/src/lib.rt": "x"},
	} {
		got := claims.Unclaimed(tree(t, files))
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("want %q, got %q", want, got)
		}
	}
}

func TestASettingTheHubDoesNotTakeIsAWarningOfTheBuild(t *testing.T) {
	t.Parallel()

	dir := tree(t, map[string]string{
		"low/BUILD.bazel": rulesLoad + "rattle_library(name = \"low\", rustc_flags = [\"x\"])\n",
		"low/src/lib.rt":  "x",
	})

	warnings := strings.Join(claims.Warnings(dir), " ")
	if claims.Unclaimed(dir) != "" ||
		!strings.Contains(warnings, "rustc_flags of the library low") {
		t.Errorf("unclaimed %q, warnings %q", claims.Unclaimed(dir), warnings)
	}
}

func TestDetectPromisesNoAnttClaimsWithoutRattleSource(t *testing.T) {
	t.Parallel()

	got := claims.Detect(tree(t, map[string]string{"antt-project.json": "{}", "src/Lib.antt": "x"}))
	if len(got) != 0 {
		t.Errorf("promised %q", got)
	}
}

func TestGatherBazelKeepsTheSampleBuildALibraryNeeds(t *testing.T) {
	t.Parallel()

	var kept bool

	files := map[string]string{
		moduleBazel:      override,
		rattleBinary:     compiler,
		"a/BUILD":        rulesLoad + "rattle_library(name = \"a\", test_deps = [\"//testdata:d\"])\n",
		"b/BUILD":        lib1("b"),
		"testdata/BUILD": rulesLoad + "rattle_library(name = \"d\")\n",
	}

	dir := tree(t, files)

	_, err := claims.GatherBazel(t.Context(), dir,
		func(_ context.Context, _ string, args ...string) error {
			kept = slices.Contains(args, "//a:a")

			return nil
		})
	if err != nil || !kept {
		_, missing := os.Stat(filepath.Join(dir, "testdata", "BUILD"))
		t.Errorf("built %v: %v %v", kept, err, missing)
	}
}

func TestCheckUsesTheInstalledToolchainWhenTheOverrideIsEmpty(t *testing.T) {
	home(t)

	space := tree(t, map[string]string{
		"rattle/MODULE.bazel": "module(name = \"rattle\")\n\n", "rattle/build/rattle": compiler,
	})
	t.Setenv("RATTLE_HOME", space)

	got := claims.Check(tree(t, map[string]string{
		moduleBazel: "module(name = \"w\")\nlocal_path_override(module_name = \"rattle\", " +
			"path = \"../nowhere\")\n",
		"app/BUILD": lib1("a"),
	}))
	if len(got.Blockers) != 0 ||
		!strings.Contains(strings.Join(got.Warnings, ""), "installed toolchain") {
		t.Errorf("%v %q", got.Blockers, got.Warnings)
	}

	hash, err := claims.Toolchain(tree(t, map[string]string{
		moduleBazel: "module(name = \"w\")\nlocal_path_override(module_name = \"rattle\", " +
			"path = \"../nowhere\")\n",
		"app/BUILD": lib1("a"),
	}))
	if err != nil || !strings.HasPrefix(hash, "sha256:") {
		t.Errorf("toolchain %q: %v", hash, err)
	}
}
