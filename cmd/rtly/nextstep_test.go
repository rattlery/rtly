package main

import (
	"strings"
	"testing"
)

const writtenCI = "- run: rtly publish --yes\n"

type trialShape struct {
	files        map[string]string
	version, tag string
	want         string
}

// The shapes of the projects in the second publish trial.
func trialShapes() map[string]trialShape {
	library := "load(\"@rattle//bazel:rules.bzl\", \"rattle_library\")\n" +
		"rattle_library(name = \"lib\")\n"
	rattle := "module(name = \"lib\")\nbazel_dep(name = \"rattle\")\n"
	broken := rattle + "local_path_override(module_name = \"rattle\", path = \"upstream\")\n"
	outside := "rattle_library(name = \"fmt\", deps = [\"//core:core\"])\n"

	return map[string]trialShape{
		"rattle-dns, a free version": {
			map[string]string{moduleFile: rattle, buildBazel: library, srcLib: "x"},
			nextPatch, "", "commit, then push the tag v" + nextPatch,
		},
		"zk, an override that leads nowhere": {
			map[string]string{moduleFile: broken, buildBazel: library, srcLib: "x"},
			nextPatch, "", "commit, then push the tag v" + nextPatch,
		},
		"core, a version the hub holds": {
			map[string]string{moduleFile: rattle, buildBazel: library, srcLib: "x"},
			takenVersion, "", "run rtly bump patch (to 0.1.1), commit, then push the tag it prints",
		},
		"rattle-json, a tag that exists": {
			map[string]string{srcLib: "x"},
			nextPatch,
			"v" + nextPatch,
			"already exists. Next, run rtly bump patch (to 1.0.2), commit, then push the tag it prints",
		},
		"rift, BUILD.bazel without MODULE.bazel": {
			map[string]string{buildBazel: library, srcLib: "x"},
			nextPatch, "", "add one in that folder with",
		},
		"clasp, a crate nobody can build": {
			map[string]string{
				"../" + moduleFile: rattle, "../core/" + buildBazel: library,
				buildBazel: outside, srcLib: "x",
			},
			nextPatch, "", "deal with what is named above",
		},
	}
}

func TestPublishAndDryRunNameTheStepThatWorks(t *testing.T) { //nolint:paralleltest // t.Chdir
	for name, one := range trialShapes() { //nolint:paralleltest // t.Chdir
		t.Run(name, func(t *testing.T) {
			_, _, deps := bumpProject(t, one.version, "")
			put(t, ".github/workflows/rattlery.yml", writtenCI)

			for path, text := range one.files {
				put(t, path, text)
			}

			if one.tag != "" {
				git(t, "init", "-q")
				git(t, "add", "-A")
				git(
					t,
					"tag",
					"--no-sign",
					one.tag,
					git(t, "commit-tree", "-m", "x", git(t, "write-tree")),
				)
			}

			err := prepareHere(deps)
			if err == nil {
				t.Fatal("publish ran on a machine that cannot")
			}

			said := err.Error()
			if !strings.Contains(said, one.want) || strings.Contains(said, "init --ci writes") ||
				strings.Contains(said, "publish again") {
				t.Error(said)
			}
		})
	}
}

func TestDryRunSaysTheStepForATakenVersionOnce(t *testing.T) { //nolint:paralleltest // t.Chdir
	_, out, deps := bumpProject(t, takenVersion, "")
	put(t, ".github/workflows/rattlery.yml", writtenCI)
	put(t, srcLib, "x")

	err := dryRun(t.Context(), deps, &publishOpts{
		dir: ".", confirm: "", bundle: nil, yes: false, inCI: false, dryRun: true,
	})
	if err != nil || strings.Count(out.String(), "run rtly bump patch") != 1 {
		t.Fatal(err, out.String())
	}
}
