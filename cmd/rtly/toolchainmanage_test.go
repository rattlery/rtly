package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/doctor"
	"github.com/rattlery/rtly/internal/toolchain"
	"github.com/rattlery/rtly/internal/winstall"
)

func (machine *fresh) toolchain(t *testing.T, args ...string) string {
	t.Helper()
	machine.out.Reset()

	err := toolchainCmd(machine.ctx(), machine.deps, args)
	if err != nil {
		t.Fatalf("toolchain %v: %v %s", args, err, machine.errs)
	}

	return machine.out.String()
}

func (machine *fresh) says(t *testing.T, want string, args ...string) {
	t.Helper()

	got := machine.toolchain(t, args...)
	if !strings.Contains(got, want) {
		t.Fatalf("toolchain %v: no %q in %s", args, want, got)
	}
}

func installedAntt(t *testing.T) string {
	t.Helper()

	root, err := toolchain.DefaultRoot()
	if err != nil {
		t.Fatal(err)
	}

	found, err := filepath.Glob(filepath.Join(root, "toolchains", "*", "bin", anttTool))
	if err != nil || len(found) != 1 {
		t.Fatal(found, err)
	}

	return found[0]
}

func TestToolchainRepeatRepairListAndRemove(t *testing.T) {
	t.Setenv("RATTLE_HOME", "")

	served := compilerHub(t)
	machine := freshMachine(t, served, "avx2")
	put(t, "rtly.toml", "toolchain = \"1.0.0\"\n")

	machine.toolchain(t, wordInstall)

	before := served.ArchiveHits.Load()

	machine.says(t, "already installed", wordInstall)

	if served.ArchiveHits.Load() != before {
		t.Fatal("a repeat install downloaded again")
	}

	antt := installedAntt(t)
	put(t, antt, "cut")
	machine.says(t, "repaired", wordInstall)

	data, err := os.ReadFile(antt) //nolint:gosec // inside this test's folder
	if err != nil || string(data) != anttTool {
		t.Fatal(string(data), err)
	}

	machine.says(t, "rtly.toml here pins it", cmdList)
	machine.says(t, "This project used it", cmdRemove, "1.0.0")
	machine.says(t, "No toolchain is installed", cmdList)
}

func TestSelfRemoveAsksAndKeepsTheConfigFolder(t *testing.T) {
	if runtime.GOOS == osWindows {
		t.Skip("Windows removes rtly through winstall, and these folders do not follow HOME there")
	}

	served := compilerHub(t)
	machine := freshMachine(t, served, "avx2")
	home := os.Getenv("HOME")
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	machine.toolchain(t, wordInstall)

	program := filepath.Join(t.TempDir(), "rtly")
	put(t, program, "x")

	err := selfRemove(machine.ctx(), machine.deps, program, nil)
	if err != nil {
		t.Fatal(err)
	}

	_, err = os.Stat(program)
	if err != nil || !strings.Contains(machine.out.String(), "Nothing was removed") {
		t.Fatal(err, machine.out)
	}

	err = selfRemove(machine.ctx(), machine.deps, program, []string{flagYes})
	if err != nil {
		t.Fatal(err)
	}

	for _, gone := range []string{program, filepath.Join(home, ".rattle")} {
		_, err = os.Stat(gone) //nolint:gosec // a folder of this test
		if err == nil {
			t.Fatal(gone, "is still there", machine.out)
		}
	}
}

func TestSelfUninstallAllLeavesAHomebrewProgramToBrew(t *testing.T) {
	if runtime.GOOS == osWindows {
		t.Skip("Homebrew does not run on Windows")
	}

	served := compilerHub(t)
	machine := freshMachine(t, served, "avx2")
	home := os.Getenv("HOME")
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	machine.toolchain(t, wordInstall)

	program := filepath.Join(t.TempDir(), "Cellar", "rtly", "1.0.0", "bin", "rtly")
	put(t, program, "x")

	err := selfRemove(machine.ctx(), machine.deps, program, []string{flagYes, flagAll})
	if err != nil {
		t.Fatal(err)
	}

	_, err = os.Stat(program)
	if err != nil || !strings.Contains(machine.out.String(), "brew uninstall rtly") {
		t.Fatal(err, machine.out)
	}

	left, err := filepath.Glob(filepath.Join(home, ".rattle", "toolchains", "*"))
	if err != nil || len(left) != 0 {
		t.Fatal("the toolchains are still there", left, err)
	}
}

func startsNoRtly(t *testing.T, config string) {
	t.Helper()

	left, err := os.ReadFile(config) //nolint:gosec // a file of this test
	if err != nil || strings.Contains(string(left), "rtly") {
		t.Fatal("cursor still starts rtly", err, string(left))
	}
}

//nolint:paralleltest // freshMachine changes the working folder
func TestWindowsUninstallTakesAll(t *testing.T) {
	served := compilerHub(t)
	machine := freshMachine(t, served, "avx2")
	base := t.TempDir()

	ownConfigHome(t, base)

	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}

	config := filepath.Join(dir, "rtly", "config")
	put(t, config, "x")

	kept := func() error { return winstall.ErrNotOurs }

	err = windowsUninstall(machine.ctx(), machine.deps, []string{flagAll}, kept)
	if !errors.Is(err, winstall.ErrNotOurs) {
		t.Fatal(err)
	}

	removed := func() error { return nil }
	entry := withCursor(t)
	mustRun(t, cmdMCP, wordInstall, "cursor")

	for _, args := range [][]string{nil, {flagYes}} {
		err = windowsUninstall(machine.ctx(), machine.deps, args, removed)
		if err != nil {
			t.Fatal(err)
		}
	}

	_, err = os.Stat(config)
	if err != nil {
		t.Fatal("settings are gone without --all", err)
	}

	startsNoRtly(t, entry)

	err = windowsUninstall(machine.ctx(), machine.deps, []string{flagYes, flagAll}, removed)
	if err != nil {
		t.Fatal(err)
	}

	_, err = os.Stat(config)
	if err == nil {
		t.Fatal("settings are still there", machine.out)
	}

	put(t, config, "x")
	mustRun(t, cmdMCP, wordInstall, "cursor")

	stuckUninstallTakesTheRest(t, machine, config, entry)
}

var errHeld = errors.New("held by another program")

func stuckUninstallTakesTheRest(t *testing.T, machine *fresh, config, entry string) {
	t.Helper()

	stuck := func() error { return errHeld }

	err := windowsUninstall(machine.ctx(), machine.deps, []string{flagAll}, stuck)
	if err == nil || !strings.Contains(err.Error(), "not everything was removed") ||
		!strings.Contains(err.Error(), errHeld.Error()) {
		t.Fatal(err)
	}

	startsNoRtly(t, entry)

	_, err = os.Stat(config)
	if err == nil {
		t.Fatal("a held program stopped the rest of --all", machine.out)
	}
}

func TestFetchLinksTheToolchainAFreshCloneLacks(t *testing.T) {
	if runtime.GOOS == osWindows {
		t.Skip("a symbolic link needs a right this user may lack on Windows")
	}

	t.Setenv("RATTLE_HOME", "")

	served := compilerHub(t)
	machine := freshMachine(t, served, "avx2")
	put(t, "MODULE.bazel", "bazel_dep(name = \"rattle\")\n"+
		"local_path_override(module_name = \"rattle\", path = \""+claims.Link+"\")\n")

	linked := func() string {
		machine.out.Reset()
		linkToolchain(machine.ctx(), machine.deps, []string{cmdFetch})

		return machine.out.String()
	}

	if got := linked(); !strings.Contains(got, "run rtly toolchain install") {
		t.Fatal(got)
	}

	machine.toolchain(t, wordInstall)

	err := os.Remove(filepath.FromSlash(claims.Link))
	if err != nil {
		t.Fatal(err)
	}

	if got := linked(); !strings.Contains(got, "Linked "+claims.Link) || claims.Unlinked(".") {
		t.Fatal(got)
	}

	if got := linked(); got != "" {
		t.Fatal(got)
	}
}

func TestAFreshCloneWithPackagesIsToldToFetch(t *testing.T) {
	if !doctor.CanPublish() {
		t.Skip("elsewhere the advice is that building needs Linux")
	}

	t.Chdir(t.TempDir())
	put(t, "MODULE.bazel", "bazel_dep(name = \"rattle\")\n"+
		"local_path_override(module_name = \"rattle\", path = \""+claims.Link+"\")\n")

	note := func() string { return strings.Join(overrideNotes("."), "\n") }

	has(t, note(), "run rtly toolchain install")
	put(t, "rtly.toml", "")
	has(t, note(), "run rtly lock")
}
