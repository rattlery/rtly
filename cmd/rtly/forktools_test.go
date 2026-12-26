package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/toolchain"
)

//nolint:paralleltest // freshMachine sets HOME
func TestForkToolchainIsNotListedRemovedOrUninstalled(t *testing.T) {
	served := compilerHub(t)
	machine := freshMachine(t, served, "avx2")
	machine.toolchain(t, wordInstall)

	root, err := toolchain.DefaultRoot()
	if err != nil {
		t.Fatal(err)
	}

	mine := filepath.Dir(filepath.Dir(installedAntt(t)))
	fork := filepath.Join(root, "toolchains", "0.1.0-preview.3")

	for _, name := range []string{"rattle", "std/std.rti", ".rattle-toolchain.json"} {
		put(t, filepath.Join(fork, name), "fork")
	}

	got := machine.toolchain(t, cmdList)
	if strings.Count(got, "\n") != 1 || !strings.HasPrefix(got, "1.0.0") {
		t.Fatal(got)
	}

	machine.out.Reset()

	plan := removal{
		program: filepath.Join(t.TempDir(), "rtly"), home: root,
		cache: "", bazel: "", config: "", managed: "", all: false, agents: nil,
	}
	put(t, plan.program, "x")

	err = plan.run(machine.ctx(), machine.deps)
	if err != nil {
		t.Fatal(err)
	}

	_, err = os.Stat(mine)
	if err == nil {
		t.Fatal("rtly's toolchain is still there", machine.out)
	}

	_, err = os.Stat(filepath.Join(fork, "rattle"))
	if err != nil {
		t.Fatal(err, machine.out)
	}

	if !strings.Contains(machine.out.String(), "  "+fork+" (not installed by rtly)\n") {
		t.Fatal(machine.out)
	}
}
