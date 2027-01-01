package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/claims"
)

// noWayOfOurs is a machine with its own build and no toolchain of ours.
func noWayOfOurs(t *testing.T, answer string) *fresh {
	t.Helper()

	got := person(t, answer)
	compareBuild(t, "rattle", anttTool)

	return got
}

func TestCompareAsksBeforeItDownloads(t *testing.T) { //nolint:paralleltest // t.Chdir
	got := noWayOfOurs(t, "\n")

	out, err := compared(t, got)
	if err != nil || !strings.Contains(got.errs.String(), question) ||
		!strings.Contains(out, "rattle: same") ||
		!saidYesBefore() {
		t.Fatal(err, out, got.errs)
	}
}

func TestCompareDownloadsNothingAfterANo(t *testing.T) { //nolint:paralleltest // t.Chdir
	got := noWayOfOurs(t, "n\n")

	_, err := compared(t, got)
	if !errors.Is(err, claims.ErrNoOwn) || err.Error() != claims.ErrNoOwn.Error() ||
		strings.Contains(got.errs.String(), "Downloading") || saidYesBefore() {
		t.Fatal(err, got.errs)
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
		strings.Contains(got.errs.String(), question) {
		t.Fatal(err, out, got.errs)
	}
}
