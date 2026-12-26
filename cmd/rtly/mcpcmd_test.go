package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/assistants"
)

// homeIn is a home inside dir, so that no test reads the agents of whoever runs it.
const goosLinux = "linux"

func homeIn(dir string) func() (assistants.Home, error) {
	return func() (assistants.Home, error) {
		return assistants.Home{
			Getenv:   func(string) string { return "" },
			LookPath: func(string) (string, error) { return "", exec.ErrNotFound },
			Run:      func(context.Context, string, ...string) ([]byte, error) { return nil, exec.ErrNotFound },
			Dir:      dir,
			Config:   filepath.Join(dir, "config"),
			GOOS:     goosLinux,
			Program:  filepath.Join(dir, "rtly"),
		}, nil
	}
}

func withCursor(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()

	err := os.Mkdir(filepath.Join(dir, ".cursor"), 0o700)
	//nolint:gosec // a program of this test
	if err == nil {
		err = os.WriteFile(
			filepath.Join(dir, "rtly"),
			nil,
			0o700,
		)
	}

	if err != nil {
		t.Fatal(err)
	}

	home, prompt := thisHome, mayPrompt
	thisHome = homeIn(dir)

	t.Cleanup(func() { thisHome, mayPrompt = home, prompt })

	return filepath.Join(dir, ".cursor", "mcp.json")
}

func onDisk(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

//nolint:paralleltest // replaces the home of the process
func TestMCPInstallAndRemove(t *testing.T) { //nolint:cyclop // one story told in steps
	config := withCursor(t)

	code, out, errText := runCLI(t, cmdMCP, wordInstall)
	if code != exitOK || !strings.Contains(out, "Cursor (cursor): not set up") || onDisk(config) {
		t.Fatalf("list: %d %s %s", code, out, errText)
	}

	code, out, errText = runCLI(t, cmdMCP, wordInstall, flagDryRun)
	if code != exitOK || !strings.Contains(out, "Cursor: would add") || onDisk(config) {
		t.Fatalf("dry run: %d %s %s", code, out, errText)
	}

	code, out, errText = runCLI(t, cmdMCP, wordInstall, flagAll, flagJSON)
	if code != exitOK || !strings.Contains(out, `"added"`) || !onDisk(config) {
		t.Fatalf("all: %d %s %s", code, out, errText)
	}

	code, out, errText = runCLI(t, cmdMCP, wordInstall, "cursor")
	if code != exitOK || !strings.Contains(out, "Cursor: already set up") {
		t.Fatalf("again: %d %s %s", code, out, errText)
	}

	code, out, errText = runCLI(t, cmdMCP, cmdRemove, flagAll)
	if code != exitOK || !strings.Contains(out, "Cursor: removed") {
		t.Fatalf("remove: %d %s %s", code, out, errText)
	}

	code, _, errText = runCLI(t, cmdMCP, wordInstall, "nothing")
	if code != exitUsage || !strings.Contains(errText, "cursor") {
		t.Errorf("unknown agent: %d %s", code, errText)
	}
}

//nolint:paralleltest // replaces the home of the process
func TestMCPInstallAsksForEachAgent(t *testing.T) {
	config := withCursor(t)
	mayPrompt = func(env) bool { return true }

	for _, answer := range []string{"n\n", "y\n"} {
		var out, errOut bytes.Buffer

		code := run(
			context.Background(),
			[]string{cmdMCP, wordInstall},
			strings.NewReader(answer),
			&out,
			&errOut,
		)
		if code != exitOK || !strings.Contains(out.String(), "Set up rtly in Cursor? [y/N]") ||
			onDisk(config) != (answer == "y\n") {
			t.Fatalf("%q: %d %s %s", answer, code, out.String(), errOut.String())
		}
	}
}

//nolint:paralleltest // replaces the home of the process
func TestDoctorNamesAgentsWithoutRtly(t *testing.T) {
	withCursor(t)

	if line := agentsWithout(); !strings.HasPrefix(line, "INFO  ") ||
		!strings.Contains(line, "Cursor") {
		t.Errorf("got %q", line)
	}
}
