package main

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/toolchain"
)

const (
	question    = "Press Enter to download ours, or n to stop [Y/n] "
	refusedSaid = "no Rattle compiler was found"
	agentSays   = "CLAUDECODE"
)

// person is a machine where someone sits at a terminal and types answer.
func person(t *testing.T, answer string) *fresh {
	t.Helper()

	got := ownFresh(t)

	for _, name := range []string{
		"CI", "GITHUB_ACTIONS", "GITLAB_CI", agentSays, "AI_AGENT", "CURSOR_AGENT",
		"GEMINI_CLI", "CODEX_SANDBOX", "CODEX_THREAD_ID",
	} {
		t.Setenv(name, "")
	}

	before := downloadTerminal
	downloadTerminal = func(any) bool { return true }

	t.Cleanup(func() { downloadTerminal = before })

	got.deps.stdin = strings.NewReader(answer)

	noYes(t)

	return got
}

// noYes takes back the yes that freshMachine leaves for the other tests.
func noYes(t *testing.T) {
	t.Helper()
	t.Setenv(agent.DownloadCompilerEnv, "")

	err := os.Remove(config.FileName)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestAPersonIsAskedOnceAndEnterDownloads(t *testing.T) { //nolint:paralleltest // t.Chdir
	got := person(t, "\n")

	publishOnce(t, got)

	asked := got.errs.String()
	if !strings.Contains(asked, question) || !strings.Contains(asked, "RATTLE_HOME") ||
		!strings.Contains(asked, "https://rattlery.dev/toolchain") ||
		!strings.Contains(got.out.String(), downloadLine) {
		t.Fatal(got.out, got.errs)
	}

	if !saidYesBefore() {
		t.Fatal("the yes was not kept")
	}

	got.errs.Reset()

	err := askToDownload(got.ctx(), got.deps, ".", "root")
	if err != nil || got.errs.Len() != 0 {
		t.Fatal(err, got.errs)
	}
}

func TestNoAndClosedInputStopAndAreNotKept(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, answer := range []string{"n\n", "no\n", "what\n", ""} {
		got := person(t, answer)

		err := claimsCmd(got.ctx(), got.deps, nil)
		if err == nil || !strings.Contains(err.Error(), ownSaid) || saidYesBefore() ||
			!strings.Contains(got.errs.String(), question) ||
			strings.Contains(got.out.String()+got.errs.String(), downloadLine) {
			t.Fatal(answer, err, got.out, got.errs)
		}
	}
}

const agentCase = "an agent"

func TestNoOneElseDownloadsUnasked(t *testing.T) { //nolint:paralleltest // t.Chdir
	for name, arrange := range map[string]func(*fresh){
		"a script": func(*fresh) { downloadTerminal = atTerminal },
		"ci":       func(*fresh) { t.Setenv("CI", "true") },
		agentCase:  func(*fresh) { t.Setenv(agentSays, "1") },
	} {
		got := person(t, "n\n")
		arrange(got)
		problem := publishOnce(t, got)

		if strings.Contains(got.errs.String(), question) ||
			!strings.Contains(problem, refusedSaid) ||
			!strings.Contains(problem, installToolchain) ||
			strings.Contains(problem, "Ask your user") != (name == agentCase) ||
			strings.Contains(got.out.String(), downloadLine) ||
			saidYesBefore() {
			t.Fatal(name, problem, got.out, got.errs)
		}

		t.Setenv("CI", "")
		t.Setenv(agentSays, "")
	}
}

func TestJSONAndYesDownloadNothingUnasked(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, flag := range []string{flagJSON, flagYes} {
		got := person(t, "n\n")

		err := askToDownload(
			noQuestions(got.ctx(), []string{cmdClaims, flag}),
			got.deps,
			".",
			"root",
		)
		if !errors.Is(err, claims.ErrNoToolchain) || got.errs.Len() != 0 {
			t.Fatal(flag, err, got.errs)
		}
	}
}

func TestOnlyYourOwnNeverAsksAndInstallIsAYes(t *testing.T) {
	got := person(t, "\n")
	t.Setenv("RTLY_LOCAL_COMPILER", "1")
	t.Setenv(agent.DownloadCompilerEnv, "1")

	problem := publishOnce(t, got)
	if !strings.Contains(problem, toolchain.OwnOnly) || got.errs.Len() != 0 || saidYesBefore() {
		t.Fatal(problem, got.errs)
	}

	t.Setenv("RTLY_LOCAL_COMPILER", "0")

	err := toolchainCmd(got.ctx(), got.deps, []string{wordInstall})
	if err != nil || strings.Contains(got.errs.String(), question) || !saidYesBefore() {
		t.Fatal(err, got.out, got.errs)
	}
}
