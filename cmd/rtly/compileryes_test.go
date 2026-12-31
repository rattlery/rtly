package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/toolchain"
)

const setUpName = "myapp"

// projectLine tells whether rtly put a download line into the project.
func projectLine(t *testing.T) bool {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(setUpName, config.FileName))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}

	return strings.Contains(string(data), "download_compiler")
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

func TestAnMCPRunIsAnAgentAndGetsTheChoice(t *testing.T) { //nolint:paralleltest // t.Setenv
	person(t, "")

	err := noCompiler(context.WithValue(context.Background(), mcpKey{}, true))
	reply := map[string]any{}
	putFailure(reply, err, exitRefused)

	failure, held := reply[keyError].(map[string]any)
	if !held {
		t.Fatal(reply)
	}

	said, held := failure["message"].(string)
	if !held || !errors.Is(err, claims.ErrNoToolchain) ||
		!strings.Contains(said, "(recommended)") ||
		!strings.Contains(said, ownBuildURL) {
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
		projectLine(t) || !saidYesBefore() {
		t.Fatal(said)
	}
}

func TestSetupLeftForLaterWritesNoYes(t *testing.T) {
	got := person(t, "n\n")
	t.Chdir(t.TempDir())

	said := setUp(t, got)
	if strings.Contains(said, downloadLine) || projectLine(t) || saidYesBefore() {
		t.Fatal(said)
	}
}

func TestSetupInAScriptNamesTheCommandAndDownloadsNothing(t *testing.T) {
	got := person(t, "")
	downloadTerminal = atTerminal

	t.Chdir(t.TempDir())

	said := setUp(t, got)
	if strings.Contains(said, downloadLine) || projectLine(t) ||
		!strings.Contains(said, "Get the compiler with: "+installToolchain+"\n") {
		t.Fatal(said)
	}
}

func TestSetupByAnAgentPutsTheChoiceToItsUser(t *testing.T) {
	got := person(t, "")
	t.Setenv(agentSays, "1")
	t.Chdir(t.TempDir())

	said := setUp(t, got)
	if !strings.Contains(said, "Ask your user") || strings.Contains(said, downloadLine) ||
		strings.Contains(said, "\n  "+installToolchain) || projectLine(t) {
		t.Fatal(said)
	}
}

func TestAnInstallOfOursLetsAScriptDownloadAgain(t *testing.T) { //nolint:paralleltest // t.Chdir
	for name, forget := range map[string]func(root string) error{
		// rtly 0.23 installed the toolchain and kept no yes.
		"older rtly": func(string) error {
			path, err := yesFile()
			if err != nil {
				return err
			}

			return os.Remove(path)
		},
		"cleaned": os.RemoveAll,
	} {
		got := person(t, "")
		downloadTerminal = atTerminal

		err := toolchainCmd(got.ctx(), got.deps, []string{wordInstall})
		if err != nil || !saidYesBefore() {
			t.Fatal(name, err, got.out, got.errs)
		}

		root, err := toolchain.DefaultRoot()
		if err == nil {
			err = forget(root)
		}

		if err != nil {
			t.Fatal(name, err)
		}

		err = askToDownload(got.ctx(), got.deps, ".", root)
		if err != nil {
			t.Fatal(name, err)
		}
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

func TestACachedArchiveIsNotInstalledWithoutAYes(t *testing.T) {
	got := person(t, "")
	downloadTerminal = atTerminal

	err := toolchainCmd(got.ctx(), got.deps, []string{wordInstall})
	if err != nil {
		t.Fatal(err, got.out, got.errs)
	}

	root, err := toolchain.DefaultRoot()
	if err != nil {
		t.Fatal(err)
	}

	yes, err := yesFile()
	if err == nil {
		err = errors.Join(os.RemoveAll(root), os.Remove(yes))
	}

	if err != nil {
		t.Fatal(err)
	}

	err = fetchToolchain(got.ctx(), got.deps, ".", func() bool { return true }, 0, func(string) {})
	if !errors.Is(err, claims.ErrNoToolchain) || installedBefore() {
		t.Fatal(err, got.out, got.errs)
	}

	t.Setenv(agentSays, "1")
	t.Chdir(t.TempDir())

	said := setUp(t, got)
	if !strings.Contains(said, "Ask your user") || installedBefore() {
		t.Fatal(said)
	}
}

func TestSetupWithAYesInstallsUnasked(t *testing.T) { //nolint:paralleltest // t.Chdir
	for name, who := range map[string]struct {
		agent    string
		terminal bool
	}{"person": {"", true}, "a script": {"", false}, agentCase: {"1", false}} {
		got := person(t, "n\n")

		if !who.terminal {
			downloadTerminal = atTerminal
		}

		t.Setenv(agentSays, who.agent)
		t.Setenv(agent.DownloadCompilerEnv, "1")
		t.Chdir(t.TempDir())

		said := setUp(t, got)
		if strings.Contains(said, "Get the compiler") || strings.Contains(said, "Ask your user") ||
			!installedBefore() {
			t.Fatal(name, said)
		}
	}
}

func TestOnlyYourOwnWithAYesSaysWhatInstallSays(t *testing.T) {
	person(t, "")
	t.Setenv("RTLY_LOCAL_COMPILER", "1")
	t.Setenv(agent.DownloadCompilerEnv, "1")

	if claims.ErrNoOwn.Error() != toolchain.OwnOnly {
		t.Fatal(claims.ErrNoOwn)
	}
}

func TestHelpNamesTheDownloadFlag(t *testing.T) {
	t.Parallel()

	for _, command := range []string{
		cmdBuild, cmdRun, cmdInstall, cmdTest, cmdCheck, cmdClaims, cmdPublish, cmdRecheck,
		cmdToolchain, cmdNew, cmdInit,
	} {
		var out, errs strings.Builder

		code := run(
			context.Background(),
			[]string{command, "--" + cmdHelp},
			strings.NewReader(""),
			&out,
			&errs,
		)
		if code != exitOK || !strings.Contains(out.String(), flagDownloadCompiler) {
			t.Fatal(command, code, out.String(), errs.String())
		}
	}
}

func TestRunTakesTheYesOfTheProjectYouAreIn(t *testing.T) { //nolint:paralleltest // t.Chdir
	for line, asked := range map[string]bool{"": true, "download_compiler = true\n": false} {
		_, ctx := installSetup(t, oneProgram)
		ctx = context.WithValue(
			ctx,
			launchKey{},
			func(string, []string, []string) error { return nil },
		)
		ctx = context.WithValue(ctx, machineKey{}, machine{
			goos:    goosLinux,
			goarch:  goarchAMD64,
			cpuinfo: os.Getenv("RATTLE_HOME") + "/../cpuinfo",
			meminfo: "",
		})

		t.Setenv("RATTLE_HOME", "")
		t.Setenv(agent.DownloadCompilerEnv, "")
		t.Chdir(t.TempDir())
		put(t, config.FileName, line)

		var out, said strings.Builder

		run(ctx, []string{cmdRun, widgets}, strings.NewReader(""), &out, &said)

		if strings.Contains(said.String(), "no Rattle compiler was found") != asked {
			t.Fatal(line, out.String(), said.String())
		}
	}
}
