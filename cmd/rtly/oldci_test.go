package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestInitCIMovesAnOldWorkflowOn(t *testing.T) { //nolint:paralleltest // t.Chdir
	toolchainHub(t)

	const workflow = ".github/workflows/rattlery.yml"

	args := []string{
		cmdInit, flagCI, "--name", anyName, flagDescription, "A library.", flagLicense, newLicense,
	}

	code, out, errOut := runCLI(t, args...)
	if code != exitOK {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}

	written, err := os.ReadFile(workflow)
	if err != nil {
		t.Fatal(err)
	}

	old := regexp.MustCompile(`version: v[0-9.]+`).
		ReplaceAllString(string(written), "version: v0.11.0")
	old = regexp.MustCompile(`action@[0-9a-f]{40} # v[0-9.]+`).
		ReplaceAllString(old, "action@ffa9571a0763aef2eba47808ecddcc0aeacfbfb2 # v0.4.0")
	writeFile(t, workflow, old)

	code, out, errOut = runCLI(t, args...)
	if code != exitOK || !strings.Contains(out, "Updated ") ||
		!strings.Contains(out, "rtly v0.11.0 to v") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}

	writeFile(t, workflow, old+"# mine\n")

	code, out, errOut = runCLI(t, args...)
	if code == exitOK || !strings.Contains(out, "pins rtly v0.11.0, which cannot publish") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}

	_, out, errOut = runCLI(t, cmdPublish, flagDryRun)
	if !strings.Contains(out, "pins rtly v0.11.0, which cannot publish") {
		t.Fatalf("out %q, err %q", out, errOut)
	}
}

func TestInitCIAsksNothingOfThisMachine(t *testing.T) {
	toolchainHub(t)
	t.Setenv("PATH", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("RATTLE_HOME", "")
	writeFile(t, "MODULE.bazel",
		"module(name = \"lib\", version = \"1.0.0\")\nbazel_dep(name = \"rattle\")\n")

	code, out, errOut := runCLI(t, cmdInit, flagCI, "--name", anyName,
		flagDescription, "A library.", flagLicense, newLicense, flagToolchain, newestHash)
	if code != exitOK || strings.Contains(out, "toolchain install") ||
		strings.Contains(out, "Bazelisk") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
}
