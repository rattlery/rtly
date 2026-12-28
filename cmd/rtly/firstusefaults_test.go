package main

import (
	"strings"
	"testing"
)

func noAgentHome(t *testing.T) {
	t.Helper()

	home := thisHome
	thisHome = homeIn(t.TempDir())

	t.Cleanup(func() { thisHome = home })
}

func TestMCPSuggestsWhatWasMeant(t *testing.T) { //nolint:paralleltest // replaces the home
	noAgentHome(t)

	typo := "instal"

	for typed, want := range map[string]string{
		"claude": "did you mean claude-code or claude-desktop?",
		"cursr":  "did you mean cursor?",
		typo:     "Did you mean install?",
	} {
		args := []string{cmdMCP, wordInstall, typed}
		if typed == typo {
			args = []string{cmdMCP, typed}
		}

		code, _, errText := runCLI(t, args...)
		if code != exitUsage || !strings.Contains(errText, want) {
			t.Errorf("%s: %d %q", typed, code, errText)
		}
	}
}

func TestMCPRemoveWithNoAgentGivesNoInstallAdvice(t *testing.T) { //nolint:paralleltest // home
	noAgentHome(t)

	out := mustRun(t, cmdMCP, cmdRemove)
	if !strings.Contains(out, "nothing to remove") || strings.Contains(out, "stdio server") {
		t.Error(out)
	}
}

func TestNewQuotesTheNameAsTyped(t *testing.T) {
	t.Chdir(t.TempDir())

	_, _, errText := runCLI(t, cmdNew, "My App")
	if !strings.Contains(errText, `"My App" cannot name a project`) {
		t.Error(errText)
	}
}

func TestInitAgentsSaysWhichFlagIsWrong(t *testing.T) {
	t.Chdir(t.TempDir())

	_, _, errText := runCLI(t, cmdInit, flagAgents, flagCI)
	if !strings.Contains(errText, "--agents takes only a folder, not --ci") {
		t.Error(errText)
	}
}

func TestOneMoreLibraryIsSaidInTheSingular(t *testing.T) {
	t.Parallel()

	var out strings.Builder

	sayManyLibraries(&out, []string{"a", "b", "c", "d"}, "dir", yourTarget)

	if !strings.Contains(out.String(), "The other one is in the BUILD files under dir") {
		t.Error(out.String())
	}
}
