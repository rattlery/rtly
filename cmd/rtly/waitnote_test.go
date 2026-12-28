package main

import (
	"bytes"
	"fmt"
	"os"
	"slices"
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

	if !strings.Contains(out.String(), "Contacting hub.example ...") {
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

	_, out, _ := runCLI(t, cmdHelp, cmdFetch)
	if strings.Contains(out, "5  publishing") || !strings.Contains(out, "4  the hub could not") ||
		!strings.Contains(out, "RTLY_HUB") || !strings.Contains(out, "rtly.lock") {
		t.Errorf("fetch help %q", out)
	}

	_, out, _ = runCLI(t, cmdHelp, "publish")
	if !strings.Contains(out, "5  publishing") {
		t.Errorf("publish help %q", out)
	}

	_, out, _ = runCLI(t, cmdHelp, cmdVersion)
	if strings.Contains(out, "4  the hub") || !strings.Contains(out, "0  done") {
		t.Errorf("version help %q", out)
	}
}

func TestVerifyWithoutLockExitsUsage(t *testing.T) {
	t.Chdir(t.TempDir())

	code, _, errText := runCLI(t, cmdVerify)
	if code != exitUsage || !strings.Contains(errText, "no rtly.lock in ") ||
		!strings.Contains(errText, "run rtly add <github.com/owner/name> first") {
		t.Errorf("code %d, stderr %q", code, errText)
	}

	err := os.WriteFile("rtly.lock", nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	code, out, _ := runCLI(t, cmdVerify)
	if code != exitOK || !strings.Contains(out, "nothing to verify") {
		t.Errorf("empty lock: code %d, out %q", code, out)
	}
}

func TestExitTableMatchesCommandCodes(t *testing.T) {
	t.Parallel()

	for _, entry := range docs() {
		if entry.name == cmdHelp {
			continue
		}

		_, out, _ := runCLI(t, cmdHelp, entry.name)

		for _, code := range []int{0, 1, 2, 3, 4, 5, 6} {
			want := slices.Contains(entry.exits, code)
			got := strings.Contains(out, fmt.Sprintf("\n  %d  ", code))

			if want != got {
				t.Errorf("%s help lists code %d: %t, want %t", entry.name, code, got, want)
			}
		}
	}

	_, out, _ := runCLI(t, cmdHelp, cmdAdd)
	if !strings.Contains(out, "takes the newest one") {
		t.Errorf("add help %q", out)
	}
}
