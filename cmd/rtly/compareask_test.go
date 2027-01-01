package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/claims"
)

const compareQuestion = "Press Enter to download it, or n to stop [Y/n] "

// noWayOfOurs is a machine with its own build and no toolchain of ours.
func noWayOfOurs(t *testing.T, answer string) *fresh {
	t.Helper()

	got := person(t, answer)
	compareBuild(t, "rattle", anttTool)

	return got
}

func TestCompareAsksItsOwnQuestion(t *testing.T) { //nolint:paralleltest // t.Chdir
	got := noWayOfOurs(t, "\n")

	out, err := compared(t, got)
	asked := got.errs.String()

	for _, part := range []string{
		"to compare your build with", "Rattlery's toolchain " + ver100 + " (",
		"The download stays in ", compareQuestion,
	} {
		if !strings.Contains(asked, part) {
			t.Error(part, asked)
		}
	}

	if err != nil || strings.Contains(asked, question) || !strings.Contains(out, "rattle: same") {
		t.Fatal(err, out, asked)
	}

	if saidYesBefore() {
		t.Fatal("the yes to compare was kept")
	}
}

func TestCompareDownloadsNothingAfterANo(t *testing.T) { //nolint:paralleltest // t.Chdir
	got := noWayOfOurs(t, "n\n")

	_, err := compared(t, got)
	if !errors.Is(err, claims.ErrNoToolchain) ||
		err.Error() != "nothing was downloaded and nothing was compared" ||
		strings.Contains(got.errs.String(), "Downloading") || saidYesBefore() {
		t.Fatal(err, got.errs)
	}
}

func TestCompareTakesAYesSavedBefore(t *testing.T) { //nolint:paralleltest // t.Chdir
	got := noWayOfOurs(t, "")

	rememberYes()

	out, err := compared(t, got)
	if err != nil || !strings.Contains(out, "rattle: same") ||
		strings.Contains(got.errs.String(), compareQuestion) {
		t.Fatal(err, out, got.errs)
	}
}

func TestCompareWithoutATerminal(t *testing.T) {
	got := noWayOfOurs(t, "")
	downloadTerminal = atTerminal

	for _, agentRun := range []string{"", "1"} {
		t.Setenv(agentSays, agentRun)

		_, err := compared(t, got)
		if err == nil || err.Error() != noCompiler(got.ctx()).Error() ||
			strings.Contains(got.errs.String(), "Downloading") {
			t.Fatal(agentRun, err, got.errs)
		}
	}

	t.Setenv(agent.DownloadCompilerEnv, "1")

	out, err := compared(t, got)
	if err != nil || !strings.Contains(out, "rattle: same") ||
		strings.Contains(got.errs.String(), compareQuestion) {
		t.Fatal(err, out, got.errs)
	}
}
