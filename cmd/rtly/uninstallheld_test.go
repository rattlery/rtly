//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func bareEnv() env {
	return env{
		stdin: nil, stdout: nil, errlog: nil, client: nil, progress: nil, canPublish: false,
	}
}

func TestUninstallGoesOnPastAHeldProgram(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first.exe"), filepath.Join(dir, "second.exe")

	writeFile(t, first, "x")
	writeFile(t, second, "x")

	err := changeInstalls(bareEnv(), func(state installs) error {
		state["github.com/a/two"] = installedPackage{Programs: []installedProgram{
			{Name: "held", Label: "", Version: "", Path: first, SHA256: digestOf(first)},
			{Name: "free", Label: "", Version: "", Path: second, SHA256: digestOf(second)},
		}}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	held, err := os.Open(first) //nolint:gosec // a file of this test
	if err != nil {
		t.Fatal(err)
	}

	defer held.Close() //nolint:errcheck // read only

	code, out, errText := runCLI(t, cmdUninstall, "two")
	if code == exitOK || !strings.Contains(errText, first) {
		t.Fatal(code, out, errText)
	}

	_, err = os.Stat(second)
	if !os.IsNotExist(err) {
		t.Fatal("the held program kept the other one", out, errText)
	}
}
