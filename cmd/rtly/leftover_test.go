package main

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/lock"
)

const plainApp = "rattle_library(\n    name = \"app\",\n)\n"

func depHub(t *testing.T) string {
	t.Helper()

	label := wireHub(t)
	writeFile(t, buildBazel, plainApp)

	return label
}

//nolint:paralleltest // t.Chdir
func TestLockNamesAndRemoveClearsWhatAStoppedRemoveLeft(t *testing.T) {
	named := false

	for write := 1; ; write++ {
		label := depHub(t)
		mustRun(t, cmdAdd, oneName)
		has(t, read(t, buildBazel), label)

		if !stopped(t, write, cmdRemove, oneName) {
			break
		}

		out := mustRun(t, cmdLock)
		if strings.Contains(out, "rtly remove "+oneName+" takes it out") {
			named = true

			has(t, mustRun(t, cmdRemove, "one"), "Removed from BUILD.bazel")
		}

		if !strings.Contains(fileText(t, lock.FileName), oneName) {
			lacks(t, read(t, buildBazel), label)
		}
	}

	if !named {
		t.Fatal("no stopped remove left a line for lock to name")
	}
}

func TestAStoppedAddLeavesNoBuildLine(t *testing.T) { //nolint:paralleltest // t.Chdir
	for write := 1; ; write++ {
		label := depHub(t)

		if !stopped(t, write, cmdAdd, oneName) {
			return
		}

		lacks(t, read(t, buildBazel), label)
	}
}

func TestRemoveLeavesAnotherLineAlone(t *testing.T) { //nolint:paralleltest // t.Chdir
	depHub(t)
	mustRun(t, cmdAdd, oneName)
	mustRun(t, cmdRemove, oneName)

	other := "@rtly_acme_other//:other"
	writeFile(
		t,
		buildBazel,
		"rattle_library(\n    name = \"one\",\n    deps = [\""+other+"\"],\n)\n",
	)

	out := mustRun(t, cmdLock)
	has(t, out, "rtly remove github.com/acme/other takes it out")
	has(t, read(t, buildBazel), other)

	code, _, errText := runCLI(t, cmdRemove, "nothing")
	if code == 0 || !strings.Contains(errText, "is not in rtly.lock") {
		t.Fatal(code, errText)
	}

	has(t, read(t, buildBazel), other)
}
