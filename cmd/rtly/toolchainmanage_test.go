package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/toolchain"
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
	if runtime.GOOS == "windows" {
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
