package main

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestWaitNotePrintsWhenSlow(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer

	stop := startWaitNote(&out, time.Millisecond, "hub.example")
	time.Sleep(50 * time.Millisecond)
	stop()

	if !strings.Contains(out.String(), "Waiting for the hub at hub.example") {
		t.Errorf("out %q", out.String())
	}
}

func TestWaitNoteQuietWhenFast(t *testing.T) {
	t.Parallel()

	var fast bytes.Buffer

	startWaitNote(&fast, time.Hour, "hub.example")()

	if fast.Len() != 0 {
		t.Errorf("fast %q", fast.String())
	}
}

func TestPipedStderrIsNotConsole(t *testing.T) {
	t.Parallel()

	var piped bytes.Buffer

	if isConsole(&piped) {
		t.Error("a buffer is not a console")
	}
}

func TestNeedsHub(t *testing.T) {
	t.Parallel()

	if !needsHub(cmdAdd) || !needsHub("doctor") || needsHub("publish") || needsHub("mcp") {
		t.Error("needsHub picks the wrong commands")
	}
}

func TestCommandHelpListsOnlyItsExitCodes(t *testing.T) {
	t.Parallel()

	_, out, _ := runCLI(t, cmdFetch, "--help")
	if strings.Contains(out, "5  publishing") || !strings.Contains(out, "4  the hub could not") ||
		!strings.Contains(out, "RTLY_HUB") || !strings.Contains(out, "rtly.lock") {
		t.Errorf("fetch help %q", out)
	}

	_, out, _ = runCLI(t, "publish", "--help")
	if !strings.Contains(out, "5  publishing") {
		t.Errorf("publish help %q", out)
	}

	_, out, _ = runCLI(t, cmdVersion, "--help")
	if strings.Contains(out, "4  the hub") || !strings.Contains(out, "0  done") {
		t.Errorf("version help %q", out)
	}
}
