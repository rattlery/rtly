package main

import (
	"os"
	"strings"
	"testing"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/pack"
)

const devLine = "dev_dependency = True"

func TestAddDevIsNotGivenToUsers(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	writeFile(t, moduleFile, appModule)
	mustRun(t, cmdAdd, leafName+"@"+ver100)

	before := projectState(t)
	has(t, mustRun(t, cmdAdd, flagDryRun, flagDev, majorName), "Would mark "+majorName)
	lacks(t, projectState(t), devLine)

	if projectState(t) != before {
		t.Fatal("the dry run changed the project")
	}

	has(t, mustRun(t, cmdAdd, flagDev, majorName), "users of your package do not get it")
	has(t, readText(t, moduleFile), devLine)
	lacks(t, readText(t, "rtly.lock"), "dev =")

	deps, err := pack.Deps(".", "github.com/acme/app", []manifest.Dep{})
	if err != nil || len(deps) != 1 || deps[0].Name != leafName {
		t.Fatalf("published %v %v", deps, err)
	}

	lacks(t, strings.Join(depWarnings(t.Context(), pack.NewListing(".")), "\n"), "major")

	has(t, mustRun(t, cmdList), kindDev, kindDirect)
	has(t, mustRun(t, cmdTree), majorName, " (dev)")
	lacks(t, mustRun(t, cmdTree, flagNoDev), majorName)
	lacks(t, mustRun(t, cmdTree, flagNoDev, flagJSON), majorName)
	mustRun(t, "verify")
	mustRun(t, "fetch")
	mustRun(t, cmdUpdate)
	has(t, readText(t, moduleFile), devLine)

	has(t, mustRun(t, cmdAdd, majorName), "is now a normal dependency")
	lacks(t, readText(t, moduleFile), devLine)
}

func TestAddDevWritesAMissingModuleFile(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)

	err := os.Remove(moduleFile)
	if err != nil {
		t.Fatal(err)
	}

	has(t, mustRun(t, cmdAdd, flagDev, leafName), "Wrote MODULE.bazel")
	has(t, readText(t, moduleFile), devLine)
	mustRun(t, cmdRemove, leafName)
	lacks(t, readText(t, moduleFile), devLine)
}

func TestTreeDepth(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, libName)

	has(t, mustRun(t, cmdTree), leafName)
	lacks(t, mustRun(t, cmdTree, flagDepth, "1"), leafName)
	lacks(t, mustRun(t, cmdTree, "--depth=1", flagJSON), leafName)
	has(t, mustRun(t, cmdTree, flagDepth, "2"), leafName)

	code, _, errText := runCLI(t, cmdTree, flagDepth, "x")
	if code != exitUsage {
		t.Fatal(code, errText)
	}
}

func TestDevOnlyDepOfAClaimedLibraryWarns(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, flagDev, leafName)

	build := "rattle_library(name = \"app\", deps = [\"@" + bazel.ModuleName(
		leafName,
	) + "//:leaf\"])\n"

	err := os.Mkdir("tests", 0o750)
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, "tests/BUILD.bazel", build)

	if got := devOnlyWarnings("."); len(got) != 0 {
		t.Fatal(got)
	}

	writeFile(t, "BUILD.bazel", build)
	has(
		t,
		strings.Join(depWarnings(t.Context(), pack.NewListing(".")), "\n"),
		"//:app depends on "+leafName,
		"rtly add "+leafName+" without --dev",
	)

	_, out, _ := runCLI(t, cmdDoctor, flagPublish)
	has(t, out, "//:app depends on "+leafName)

	mustRun(t, cmdAdd, leafName)

	if got := devOnlyWarnings("."); len(got) != 0 {
		t.Fatal(got)
	}
}
