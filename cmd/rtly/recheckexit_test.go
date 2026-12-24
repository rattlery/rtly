package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/toolchain"
)

func TestRecheckWithoutAWorkspaceIsUnsupported(t *testing.T) {
	t.Parallel()

	got := finish(cmdRecheck, toolchain.ErrNoWorkspace, exitRefused)
	if got != exitUnsupported {
		t.Fatalf("exit %d", got)
	}
}

func TestRecheckSaysThatGCCIsMissing(t *testing.T) {
	served := recheckHub(t)
	got := freshMachine(t, served, "avx2")

	for _, name := range []string{"gcc", "gcc.exe"} {
		err := os.Remove(filepath.Join(os.Getenv("PATH"), name)) //nolint:gosec // the test's own
		if err != nil {
			t.Fatal(err)
		}
	}

	err := recheckCmd(got.ctx(), got.deps, []string{libName + "@" + ver100})
	if finish(cmdRecheck, err, exitRefused) != exitUnsupported ||
		!strings.Contains(err.Error(), "needs gcc") ||
		!strings.Contains(err.Error(), "sudo apt install gcc") ||
		strings.Contains(err.Error(), "bazel is not") {
		t.Fatal(err, got.out, got.errs)
	}

	t.Setenv("PATH", t.TempDir())

	err = recheckCmd(got.ctx(), got.deps, []string{libName + "@" + ver100})
	if finish(cmdRecheck, err, exitRefused) != exitUnsupported ||
		!strings.Contains(err.Error(), "bazel is not on PATH") ||
		!strings.Contains(err.Error(), "sudo apt install gcc") {
		t.Fatal(err, got.out, got.errs)
	}
}
