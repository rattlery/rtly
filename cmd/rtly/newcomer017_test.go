package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTheFirstScreenNamesTheDailyCommands(t *testing.T) {
	t.Parallel()

	out := mustRun(t, cmdHelp)
	has(t, out, "rtly run, install, toolchain, doctor: programs and setup")
}

func TestANewProjectTellsAClonerAndShowsAFailedTest(t *testing.T) {
	t.Chdir(t.TempDir())
	mustRun(t, cmdNew, "myapp")

	for name, want := range map[string]string{
		moduleFile: "run rtly fetch",
		bazelRC:    "--test_output=errors",
	} {
		body, err := os.ReadFile(filepath.Clean("myapp/" + name))
		if err != nil {
			t.Fatal(err)
		}

		has(t, string(body), want)
	}
}

func TestBuildAndTestNameTheBazelCommand(t *testing.T) {
	t.Parallel()

	for word, command := range map[string]string{
		verbBuild: "bazel build //...", "te" + "st": "bazel test //...",
	} {
		_, _, errText := runCLI(t, word)
		has(t, errText, command)
	}
}
