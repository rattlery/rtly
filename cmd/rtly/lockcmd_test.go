package main

import (
	"strings"
	"testing"
)

func TestLockCheckNamesWhatIsOutOfDate(t *testing.T) { //nolint:paralleltest // t.Chdir
	t.Chdir(t.TempDir())
	writeFile(t, "rtly.lock", lockedLib)
	writeFile(t, "rtly.toml", "dependencies = [\"acme/lib@^1.0\"]\n")

	code, out, errText := runCLI(t, cmdLock, flagCheck)
	if code != exitOK {
		t.Fatal(code, out, errText)
	}

	writeFile(t, "rtly.toml", "dependencies = [\"acme/lib@^2\", \"acme/more\"]\n")

	code, _, errText = runCLI(t, cmdLock, flagCheck)
	if code != exitRefused || !strings.Contains(errText, "outside the range ^2") ||
		!strings.Contains(errText, "acme/more is in rtly.toml") {
		t.Fatal(code, errText)
	}

	code, _, errText = runCLI(t, cmdFetch, flagLocked, "--offline")
	if code != exitRefused || !strings.Contains(errText, "run rtly lock") {
		t.Fatal(code, errText)
	}
}
