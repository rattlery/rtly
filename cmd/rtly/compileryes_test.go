package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/config"
)

const setUpName = "myapp"

func allows(t *testing.T, dir string) bool {
	t.Helper()

	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	return cfg.DownloadCompiler
}

func TestEachYesLetsAScriptDownload(t *testing.T) { //nolint:paralleltest // t.Chdir
	for name, yes := range map[string]func(){
		"variable": func() { t.Setenv(agent.DownloadCompilerEnv, "1") },
		"earlier":  rememberYes,
		"line":     func() { put(t, config.FileName, "download_compiler = true\n") },
		"pin":      func() { put(t, config.FileName, "toolchain = \""+ver100+"\"\n") },
	} {
		got := person(t, "")
		downloadTerminal = atTerminal

		yes()
		publishOnce(t, got)

		if !strings.Contains(got.out.String(), downloadLine) {
			t.Fatal(name, got.out, got.errs)
		}
	}
}

func TestTheFlagAndTheUserConfigAllowOneRun(t *testing.T) {
	t.Setenv(agent.DownloadCompilerEnv, "")

	dir := t.TempDir()
	put(t, filepath.Join(dir, noticeDir, "config.toml"), "download_compiler = true\n")

	none := userConfig(t.TempDir())

	for _, item := range []struct {
		args     []string
		settings userSettings
	}{
		{args: []string{cmdTest, flagDownloadCompiler}, settings: none},
		{args: []string{cmdNew, "other", flagDownloadCompiler}, settings: none},
		{args: []string{cmdTest}, settings: userConfig(dir)},
	} {
		rest, back := takeDownloadCompiler(item.args, &item.settings)
		allowed := agent.DownloadCompiler()

		back()

		if !allowed || strings.Contains(strings.Join(rest, " "), flagDownloadCompiler) ||
			agent.DownloadCompiler() {
			t.Fatal(item.args, rest, allowed)
		}
	}
}

func TestAnMCPRunIsAnAgentAndJSONHoldsTheChoice(t *testing.T) { //nolint:paralleltest // t.Setenv
	person(t, "")

	err := noCompiler(context.WithValue(context.Background(), mcpKey{}, true), 1)
	reply := map[string]any{}
	putFailure(reply, err, exitRefused)

	failure, held := reply[keyError].(map[string]any)
	if !held {
		t.Fatal(reply)
	}

	facts, held := failure["compiler"].(map[string]any)
	if !held {
		t.Fatal(reply)
	}

	ask, held := facts["ask_user"].(bool)
	if !held || !ask || !errors.Is(err, claims.ErrNoToolchain) ||
		!strings.Contains(err.Error(), "(recommended)") ||
		!strings.Contains(err.Error(), ownBuildURL) {
		t.Fatal(err, reply)
	}
}

// setUp makes a new app from a folder of its own and gives what rtly said.
func setUp(t *testing.T, got *fresh) string {
	t.Helper()

	err := newCmd(got.ctx(), got.deps, []string{setUpName})
	if err != nil {
		t.Fatal(err, got.out, got.errs)
	}

	return got.out.String() + got.errs.String()
}

func TestSetupAsksAPersonAndInstalls(t *testing.T) {
	got := person(t, "\n")
	t.Chdir(t.TempDir())

	said := setUp(t, got)
	if !strings.Contains(said, "Get the compiler now?") || !strings.Contains(said, downloadLine) ||
		!allows(t, setUpName) || !saidYesBefore() {
		t.Fatal(said)
	}
}

func TestSetupLeftForLaterWritesNoYes(t *testing.T) {
	got := person(t, "n\n")
	t.Chdir(t.TempDir())

	said := setUp(t, got)
	if strings.Contains(said, downloadLine) || allows(t, setUpName) || saidYesBefore() {
		t.Fatal(said)
	}
}

func TestSetupInAScriptWritesTheLineAndDownloadsNothing(t *testing.T) {
	got := person(t, "")
	downloadTerminal = atTerminal

	t.Chdir(t.TempDir())

	said := setUp(t, got)
	if strings.Contains(said, downloadLine) || !allows(t, setUpName) ||
		!strings.Contains(said, "Get the compiler with: "+installToolchain+" (") {
		t.Fatal(said)
	}
}

func TestSetupByAnAgentWaitsForItsUsersChoice(t *testing.T) {
	got := person(t, "")
	t.Setenv(agentSays, "1")
	t.Chdir(t.TempDir())

	said := setUp(t, got)
	if !strings.Contains(said, "Ask your user") || strings.Contains(said, downloadLine) ||
		strings.Contains(said, "\n  "+installToolchain) || allows(t, setUpName) {
		t.Fatal(said)
	}

	t.Chdir(setUpName)

	err := toolchainCmd(got.ctx(), got.deps, []string{wordInstall})
	if err != nil || !allows(t, ".") {
		t.Fatal(err, got.out, got.errs)
	}
}

func TestSetupWithOnlyYourOwnWritesNothing(t *testing.T) {
	got := person(t, "\n")
	t.Setenv("RTLY_LOCAL_COMPILER", "1")
	t.Chdir(t.TempDir())

	setUp(t, got)

	_, err := os.Stat(filepath.Join(setUpName, config.FileName))
	if err == nil {
		t.Fatal(got.out)
	}
}
