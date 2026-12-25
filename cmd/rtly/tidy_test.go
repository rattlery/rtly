package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

func label(pkg string) string { return "@" + bazel.ModuleName(pkg) + "//:lib" }

func TestTidyListsAndRemovesTheUnusedOnes(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, flagDev, leafName)
	mustRun(t, cmdAdd, majorName)
	has(t, mustRun(t, cmdTidy), leafName+" is not used", majorName+" is not used", "tidy --fix")

	err := os.Mkdir("tests", 0o750)
	if err != nil {
		t.Fatal(err)
	}

	writeFile(
		t,
		"tests/BUILD.bazel",
		"rattle_test(name = \"t\", deps = [\""+label(leafName)+"\"])\n",
	)
	writeFile(t, "BUILD.bazel", "# \""+label(majorName)+"\"\n")

	before := projectState(t)
	out := mustRun(t, cmdTidy, flagJSON)
	has(t, out, `"unused"`, majorName)
	lacks(t, out, leafName)

	if projectState(t) != before {
		t.Fatal("tidy changed the project")
	}

	code, out, errOut := runCLI(t, cmdTidy, flagFix, flagOffline)
	if code != 0 {
		t.Fatal(code, out, errOut)
	}

	has(t, out, "Removed "+majorName)
	has(t, errOut, "offline, not asked")
	lacks(t, readText(t, moduleFile), bazel.ModuleName(majorName))
	has(t, readText(t, moduleFile), bazel.ModuleName(leafName))
	has(t, mustRun(t, cmdTidy, flagFix), "Nothing to tidy", "not your code")
}

func TestTidyLeavesWhatAnotherPackageNeeds(t *testing.T) {
	const minorName = "github.com/acme/minor"

	uses := "deps = [\"" + label(minorName) + "\"]\n"

	for place, one := range map[string]struct {
		project string
		add     []string
	}{
		"after update": {"", []string{cmdUpdate, leafName}},
		"published":    {"widgets", []string{cmdAdd, leafName + "@^2"}},
		"dev":          {"widgets", []string{cmdAdd, flagDev, leafName + "@^2"}},
	} {
		t.Run(place, func(t *testing.T) {
			settleHub(t)

			if one.project != "" {
				mustRun(t, cmdNew, "github.com/ada/"+one.project)
				t.Chdir(one.project)
			}

			mustRun(t, cmdAdd, minorName)
			mustRun(t, one.add...)
			writeFile(t, "BUILD.bazel", uses)
			has(t, readText(t, moduleFile), bazel.ModuleName(leafName))

			before := projectState(t) + readText(t, moduleFile)
			if one.project != "" {
				before += readText(t, "rattlery.json") + readText(t, "rtly.toml")
			}

			has(t, mustRun(t, cmdTidy, flagFix), "Nothing to tidy")

			after := projectState(t) + readText(t, moduleFile)
			if one.project != "" {
				after += readText(t, "rattlery.json") + readText(t, "rtly.toml")
			}

			if after != before {
				t.Fatal("tidy --fix changed what another package needs: " + after)
			}
		})
	}
}

func TestTidyTakesAnAssetNameForNoPackage(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, leafName)
	writeFile(t, "install.sh", "curl -LO https://example.com/rtly_${OS}_amd64.tar.gz\n")
	has(t, mustRun(t, cmdTidy, flagFix), "Removed "+leafName)
}

func TestTidyKeepsWhatIsNamedAnywhere(t *testing.T) { //nolint:paralleltest // t.Chdir
	module := bazel.ModuleName(leafName)
	dep := "deps = [\"" + label(leafName) + "\"]\n"
	nested := "bazel_dep(name = \"" + module + "\", version = \"1.0.0\")\n"

	for place, files := range map[string]map[string]string{ //nolint:paralleltest // t.Chdir
		"bazelrc":       {"tools/ci.bazelrc": "build --@" + module + "//:fast=1\n"},
		"BUILD suffix":  {"third_party/zlib.BUILD": dep},
		"scl":           {"defs.scl": "LIB = \"" + label(leafName) + "\"\n"},
		"nested module": {"sub/MODULE.bazel": nested, "sub/BUILD": dep},
		"version pin": {"more.MODULE.bazel": "single_version_override(module_name = \"" +
			module + "\", version = \"1.0.0\")\n"},
		"script": {"run.sh": "bazel run " + label(leafName) + "\n"},
		"shell":  {"run.sh": "bazel run @" + module[:len("rtly_")] + "${NAME}//:lib\n"},
	} {
		t.Run(place, func(t *testing.T) {
			settleHub(t)
			mustRun(t, cmdAdd, leafName)

			for path, text := range files {
				err := os.MkdirAll(filepath.Dir(path), 0o750)
				if err != nil {
					t.Fatal(err)
				}

				writeFile(t, path, text)
			}

			keptByTidy(t)
		})
	}
}

func TestTidyReadsBehindLinks(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, leafName)

	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "BUILD"), "deps = [\""+label(leafName)+"\"]\n")
	symlink(t, outside, "linked")
	keptByTidy(t)

	err := os.Remove("linked")
	if err != nil {
		t.Fatal(err)
	}

	symlink(t, filepath.Join(outside, "gone"), "broken")
	has(t, mustRun(t, cmdTidy, flagFix), leafName+" may be used", "broken cannot be read")

	err = os.Remove("broken")
	if err != nil {
		t.Fatal(err)
	}

	// Bazel's own links lead to the packages it fetched, and a link back up ends.
	built := filepath.Join(t.TempDir(), "execroot", "_main")

	err = os.MkdirAll(built, 0o750)
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(built, "BUILD"), "deps = [\""+label(leafName)+"\"]\n")
	symlink(t, built, "bazel-bin")
	symlink(t, ".", "self")
	has(t, mustRun(t, cmdTidy, flagFix), "Removed "+leafName)
}

func TestTidyKeepsWhatLeadsToANamedPackage(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, majorName)

	err := os.Mkdir("sub", 0o750)
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, "sub/MODULE.bazel", "module(name = \"sub\")\n")
	writeFile(t, "sub/BUILD", "deps = [\""+label(leafName)+"\"]\n")
	keptByTidy(t)
	has(t, mustRun(t, cmdTidy), "sub/BUILD names "+leafName+", which would leave with it")

	err = os.Remove("sub/BUILD")
	if err != nil {
		t.Fatal(err)
	}

	has(t, mustRun(t, cmdTidy, flagFix), "Removed "+majorName)
}

func TestTidyReadsWhatTheProjectPointsAt(t *testing.T) { //nolint:paralleltest // t.Chdir
	const rcName = ".bazelrc"

	flags := "build --@" + bazel.ModuleName(leafName) + "//:fast=1\n"
	override := func(path string) string {
		return "local_path_override(module_name = \"other\", path = \"" + path + "\")\n"
	}

	for place, one := range map[string]struct{ file, line, away, text string }{ //nolint:paralleltest // t.Chdir
		"import":      {rcName, "import %workspace%/../shared.rc\n", "../shared.rc", flags},
		"try-import":  {rcName, "try-import ABS/flags\n", "ABS/flags", flags},
		"override":    {moduleFile, override("../other"), "../other/BUILD", label(leafName)},
		"gone import": {rcName, "import ABS/gone\n", "ABS/unrelated", ""},
		"untold":      {moduleFile, "local_path_override(module_name = \"o\", path = HERE)\n", "ABS/x", ""},
	} {
		t.Run(place, func(t *testing.T) {
			settleHub(t)
			mustRun(t, cmdAdd, leafName)

			outside := t.TempDir()
			away := strings.ReplaceAll(one.away, "ABS", outside)

			err := os.MkdirAll(filepath.Dir(away), 0o750)
			if err != nil {
				t.Fatal(err)
			}

			writeFile(t, away, one.text)

			line := strings.ReplaceAll(one.line, "ABS", outside)
			writeFile(t, one.file, readText(t, one.file)+line)
			keptByTidy(t)
		})
	}
}

func symlink(t *testing.T, target, name string) {
	t.Helper()

	err := os.Symlink(target, name)
	if err != nil {
		t.Skip("no links here: ", err)
	}
}

func keptByTidy(t *testing.T) {
	t.Helper()

	before := readText(t, moduleFile)
	out := mustRun(t, cmdTidy, flagFix)
	lacks(t, out, "Removed")
	lacks(t, out, "is not used")

	if readText(t, moduleFile) != before {
		t.Fatal("tidy --fix removed a package in use: " + out)
	}
}

func TestTidyLeavesWhatCodeMayName(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, leafName)

	for _, code := range []string{
		`deps = ["@rtly_" + name + "//:lib" for name in NAMES]`,
		`deps = ["@%s//:lib" % name]`,
		`deps = ["@{}//:lib".format(name)]`,
	} {
		writeFile(t, "deps.bzl", code+"\n")

		before := projectState(t)
		has(t, mustRun(t, cmdTidy, flagFix), leafName+" may be used", "deps.bzl")

		if projectState(t) != before {
			t.Fatal("--fix changed the project: " + code)
		}
	}

	writeFile(t, "deps.bzl", `deps = ["@platforms//os:" + os, "@other_" + name]`+"\n")
	has(t, mustRun(t, cmdTidy), leafName+" is not used")
}
