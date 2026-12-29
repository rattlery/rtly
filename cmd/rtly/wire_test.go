package main

import (
	"os"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const oneName = "github.com/acme/one"

func wireHub(t *testing.T) string {
	t.Helper()
	settleHub(t).AddReleases(t, oneName, releasesOf(map[string][]byte{
		ver100: fetchtest.TarFiles(t, "module one\n", "{}", map[string]string{
			"BUILD.bazel": oneLibrary,
		}),
	}))

	return "\"@" + bazel.ModuleName(oneName) + "//:one\""
}

func TestAddWiresTheOnlyTargetAndRemoveTakesItOut(t *testing.T) { //nolint:paralleltest // t.Chdir
	label := wireHub(t)
	build := "rattle_library(\n    name = \"app\",\n    deps = [\n        \"//:std\",  # keep\n    ],\n)\n" +
		"\nrattle_test(\n    name = \"app_test\",\n    crate = \":app\",\n)\n"
	writeFile(t, "BUILD.bazel", build)

	has(t, mustRun(t, cmdAdd, flagDryRun, oneName), "Would add to BUILD.bazel line 5")

	if readText(t, "BUILD.bazel") != build {
		t.Fatal("the dry run wrote the BUILD file")
	}

	out := mustRun(t, cmdAdd, oneName)
	has(t, out, "\n  BUILD.bazel line 5: ")
	has(t, out, " in //:app\n")
	lacks(t, out, "Use it in a BUILD file")
	has(t, readText(t, "BUILD.bazel"), "# keep\n        "+label+",\n    ],")

	wired := readText(t, "BUILD.bazel")
	has(t, mustRun(t, cmdAdd, oneName), "already has")

	if readText(t, "BUILD.bazel") != wired {
		t.Fatal("a second add changed the BUILD file")
	}

	has(t, mustRun(t, cmdRemove, oneName, flagJSON), "unwired")

	if readText(t, "BUILD.bazel") != build {
		t.Fatal(readText(t, "BUILD.bazel"))
	}
}

func TestAddToPicksTheTargetAndLeavesTheRest(t *testing.T) { //nolint:paralleltest // t.Chdir
	label := wireHub(t)
	build := "rattle_library(name = \"a\", deps = [\"//:x\"])\n" +
		"rattle_binary(name = \"b\", deps = DEPS)\n"

	err := os.Mkdir("tools", 0o750)
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, "tools/BUILD", build)

	has(t, mustRun(t, cmdAdd, oneName), "Use it in a BUILD file")
	notDone(t, "its deps are not a plain list", cmdAdd, oneName, "--to=//tools:b")
	badTarget(t, "no Rattle target //tools:c", cmdAdd, oneName, flagTo, "tools:c")

	if readText(t, "tools/BUILD") != build {
		t.Fatal("rtly edited what it should leave")
	}

	has(t, mustRun(t, cmdAdd, oneName, flagTo, "tools:a", flagJSON), "wired")
	has(t, readText(t, "tools/BUILD"), "deps = [\"//:x\", "+label+"])")
	mustRun(t, cmdRemove, oneName)

	if readText(t, "tools/BUILD") != build {
		t.Fatal(readText(t, "tools/BUILD"))
	}
}

// notDone runs an add whose --to cannot be done and gives back what it printed.
func notDone(t *testing.T, reason string, args ...string) string {
	t.Helper()

	code, out, errText := runCLI(t, args...)
	if code != exitRefused {
		t.Fatal(args, code, out, errText)
	}

	has(t, out+errText, "added, but --to", reason)

	return out
}

// badTarget runs an add with a --to that names nothing, which must change nothing.
func badTarget(t *testing.T, reason string, args ...string) string {
	t.Helper()

	before := projectState(t)

	code, out, errText := runCLI(t, args...)
	if code != exitRefused {
		t.Fatal(args, code, out, errText)
	}

	has(t, out+errText, reason, "nothing was changed")

	if projectState(t) != before {
		t.Fatal("a wrong --to changed the project")
	}

	return out
}

func TestAddWithAWrongTargetListsTheTargets(t *testing.T) { //nolint:paralleltest // t.Chdir
	wireHub(t)
	writeFile(t, "BUILD.bazel", "rattle_library(name = \"app\", deps = [])\n")

	badTarget(
		t,
		"Run it again with one of: //:app (BUILD.bazel).",
		cmdAdd,
		oneName,
		flagTo,
		":nope",
	)
}

func TestAddDevReachesATestTargetWithoutDeps(t *testing.T) { //nolint:paralleltest // t.Chdir
	label := wireHub(t)
	writeFile(t, "BUILD.bazel", "rattle_library(\n    name = \"app\",\n)\n\n"+
		"rattle_test(\n    name = \"app_test\",\n    crate = \":app\",\n)\n")

	advice := mustRun(t, cmdAdd, flagDev, oneName)
	has(t, advice, "never a library", "with the library //:app",
		"add it without --dev", ": rtly add "+oneName+" --to //:app_test")
	lacks(t, advice, "rtly add --dev")
	lacks(t, advice, "deps of your target")
	has(t, mustRun(t, cmdAdd, flagDev, oneName, flagTo, "//:app_test"),
		"in the test_deps of //:app", "their build would stop")
	has(
		t,
		readText(t, "BUILD.bazel"),
		"name = \"app\",\n    test_deps = ["+label+"],\n)\n\nrattle_test(\n    name = \"app_test\",\n"+
			"    crate = \":app\",\n)\n",
	)
	has(
		t,
		mustRun(t, cmdAdd, oneName, flagTo, "//:app_test"),
		"//:app already has",
		"in its test_deps.",
	)

	// Bazel refuses a label in both lists.
	mustRun(t, cmdAdd, oneName, flagTo, "//:app")
	has(t, readText(t, "BUILD.bazel"), "test_deps = [],", "deps = ["+label+"]")
	has(t, mustRun(t, cmdAdd, oneName, flagTo, "//:app_test"), "//:app already has", "in its deps.")
	mustRun(t, cmdRemove, oneName)
	lacks(t, readText(t, "BUILD.bazel"), label)
}

func TestAddDevNamesATestTargetWithItsOwnDeps(t *testing.T) { //nolint:paralleltest // t.Chdir
	wireHub(t)
	writeFile(t, "BUILD.bazel", "rattle_library(name = \"app\", deps = [])\n\n"+
		"rattle_test(name = \"app_test\", deps = [])\n")

	has(t, mustRun(t, cmdAdd, flagDev, oneName),
		"rtly add --dev "+oneName+" --to //:app_test")
}

func TestAddDevWarnsOfALibraryThatStillListsIt(t *testing.T) { //nolint:paralleltest // t.Chdir
	wireHub(t)
	writeFile(t, "BUILD.bazel", "rattle_library(name = \"app\", deps = [])\n")
	mustRun(t, cmdAdd, oneName)

	has(t, mustRun(t, cmdAdd, flagDev, oneName),
		"the library //:app in BUILD.bazel still depends on "+oneName)
}

func TestAddAfterTwoEntriesOnOneLineRepeatsNone(t *testing.T) { //nolint:paralleltest // t.Chdir
	label := wireHub(t)

	for _, newline := range []string{"\n", "\r\n"} {
		for _, deps := range []string{
			"[\n        \"//:a\", \"//:b\",\n    ]",
			"[\"//:x\",\n        \"//:a\", \"//:b\",\n    ]",
		} {
			build := strings.ReplaceAll(
				"rattle_library(\n    name = \"app\",\n    deps = "+deps+",\n)\n", "\n", newline)
			writeFile(t, "BUILD.bazel", build)
			mustRun(t, cmdAdd, oneName)
			has(t, readText(t, "BUILD.bazel"),
				"\"//:b\","+newline+"        "+label+","+newline+"    ]")
			mustRun(t, cmdRemove, oneName)

			if readText(t, "BUILD.bazel") != build {
				t.Fatalf("%q", readText(t, "BUILD.bazel"))
			}
		}
	}
}

func TestAddToThatCannotBeDoneSaysWhyAndFails(t *testing.T) { //nolint:paralleltest // t.Chdir
	wireHub(t)
	writeFile(t, "BUILD.bazel", "rattle_binary(name = \"app\", deps = DEPS)\n")

	has(t, mustRun(t, cmdAdd, oneName), "Left //:app as it is: its deps are not a plain list")
	notDone(t, "its deps are not a plain list", cmdAdd, oneName, flagTo, "@//:app")
	notDone(t, "no target given", cmdAdd, oneName, "--to=")
	notDone(t, "has no rattle_library", cmdAdd, "github.com/acme/leaf", flagTo, ":app")
	notDone(t, "its deps are not a plain list", cmdAdd, oneName, flagTo, ":app", flagDryRun)
	has(
		t,
		notDone(
			t,
			"its deps are not a plain list",
			cmdAdd,
			oneName,
			"github.com/acme/leaf",
			flagTo,
			":app",
		),
		"Use it in a BUILD file",
	)

	out := badTarget(t, "no Rattle target //:gone", cmdAdd, oneName, flagTo, "gone", flagJSON)
	has(t, out, `"error"`, "no Rattle target //:gone")
	has(t, readText(t, "rtly.lock"), oneName)

	err := os.Remove("MODULE.bazel")
	if err != nil {
		t.Fatal(err)
	}

	badTarget(t, "no MODULE.bazel", cmdAdd, oneName, flagTo, ":app")
	badTarget(t, "no MODULE.bazel", cmdAdd, oneName, flagTo, ":app", flagDryRun)
}

func TestAddDevToALibraryWarns(t *testing.T) { //nolint:paralleltest // t.Chdir
	wireHub(t)
	writeFile(t, "BUILD.bazel", "rattle_library(name = \"lib\", deps = [])\n")

	has(t, mustRun(t, cmdAdd, flagDev, oneName, flagTo, ":lib"), "Warning: //:lib is a library")
}

func TestRemoveCleansTheFilesAfterOneItCannotWrite(t *testing.T) { //nolint:paralleltest // t.Chdir
	wireHub(t)
	mustRun(t, cmdAdd, oneName)

	build := "rattle_binary(name = \"b\", deps = [\"@" + bazel.ModuleName(oneName) + "//:one\"])\n"

	for _, folder := range []string{"a", "z"} {
		err := os.Mkdir(folder, 0o750)
		if err != nil {
			t.Fatal(err)
		}
	}

	writeFile(t, "real.txt", build)
	writeFile(t, "z/BUILD", build)

	err := os.Symlink("../real.txt", "a/BUILD")
	if err != nil {
		t.Skip(err)
	}

	has(t, mustRun(t, cmdRemove, oneName), "is a link", "Removed from z/BUILD")
}
