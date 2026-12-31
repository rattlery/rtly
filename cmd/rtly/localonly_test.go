package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/claims"
)

const ownSaid = "no compiler of your own was found"

func ownFresh(t *testing.T) *fresh {
	t.Helper()

	box := freshMachine(t, compilerHub(t), "avx2")
	t.Setenv("RTLY_LOCAL_COMPILER", "")

	unset(t)

	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("AppData", config)

	return box
}

func unset(t *testing.T) {
	t.Helper()

	err := os.Unsetenv("RTLY_LOCAL_COMPILER")
	if err != nil {
		t.Fatal(err)
	}
}

func ownConfig(t *testing.T, text string) {
	t.Helper()

	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}

	put(t, filepath.Join(config, "rtly", "config.toml"), text)
}

func TestTheFlagAndTheConfigTurnTheOwnCompilerOn(t *testing.T) { //nolint:paralleltest // t.Chdir
	ownFresh(t)

	const inConfig = "local_compiler = true\n"

	for _, item := range []struct {
		config, env string
		args        []string
		want        bool
	}{
		{config: "", env: "", args: []string{cmdBuild}, want: false},
		{config: "", env: "", args: []string{cmdBuild, flagLocalCompiler}, want: true},
		{config: "", env: "", args: []string{flagLocalCompiler, cmdTest}, want: true},
		{config: "", env: "", args: []string{cmdRun, "--", flagLocalCompiler}, want: false},
		{config: inConfig, env: "", args: []string{cmdPublish}, want: true},
		{config: inConfig, env: "0", args: []string{cmdPublish}, want: false},
		{config: "", env: "1", args: []string{cmdRecheck}, want: true},
	} {
		ownConfig(t, item.config)

		if item.env != "" {
			t.Setenv("RTLY_LOCAL_COMPILER", item.env)
		} else {
			unset(t)
		}

		rest, restore, config := takeLocalCompiler(item.args)
		got := agent.LocalCompiler()

		restore()

		if len(config.faults) != 0 || got != item.want {
			t.Fatal(item, got, rest)
		}
	}
}

func TestWithoutAnOwnCompilerItStopsAndDownloadsNothing(t *testing.T) {
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")
	t.Setenv(agent.DownloadCompilerEnv, "")
	t.Setenv("RTLY_LOCAL_COMPILER", "1")

	for _, err := range []error{
		publishCmd(got.ctx(), got.deps, []string{flagYes}),
		claimsCmd(got.ctx(), got.deps, nil),
	} {
		if err == nil || !strings.Contains(err.Error(), ownSaid) ||
			!strings.Contains(err.Error(), "https://rattlery.dev/toolchain") {
			t.Fatal(err)
		}
	}

	err := toolchainCmd(got.ctx(), got.deps, []string{wordInstall})
	if err == nil || !strings.Contains(err.Error(), "downloads none") {
		t.Fatal(err)
	}

	if served.ArchiveHits.Load() != 0 {
		t.Fatal(got.out, got.errs)
	}
}

func TestAnInstalledToolchainOfOursIsNotUsed(t *testing.T) {
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")
	t.Setenv(agent.DownloadCompilerEnv, "")

	err := toolchainCmd(got.ctx(), got.deps, []string{wordInstall})
	if err != nil {
		t.Fatal(err, got.errs)
	}

	_, err = claims.Antt()
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("RTLY_LOCAL_COMPILER", "1")

	path, anttErr := claims.Antt()
	if !errors.Is(anttErr, claims.ErrNoOwn) {
		t.Fatal(path, anttErr)
	}

	err = claimsCmd(got.ctx(), got.deps, nil)
	if err == nil || !strings.Contains(err.Error(), ownSaid) {
		t.Fatal(err, got.out, got.errs)
	}
}

func TestAnOwnBuildIsUsedAndNothingIsDownloaded(t *testing.T) {
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")
	home := t.TempDir()

	put(t, filepath.Join(home, "rattle", "build", "rattle"), "rattle")
	put(t, filepath.Join(home, "rattle", "MODULE.bazel"), "module(name = \"rattle\")\n")
	t.Setenv("RATTLE_HOME", home)
	t.Setenv("RTLY_LOCAL_COMPILER", "1")

	publishOnce(t, got)

	if served.ArchiveHits.Load() != 0 || claims.OwnRattle() != filepath.Join(home, "rattle") {
		t.Fatal(claims.OwnRattle(), got.out, got.errs)
	}
}
