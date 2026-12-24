package main

import (
	"os"
	"strings"
	"testing"
)

func TestALockFromANewerRtlyStops(t *testing.T) { //nolint:paralleltest // t.Chdir
	oneHub(t)
	mustRun(t, cmdAdd, libName)

	locked := readText(t, "rtly.lock") + "future = 1\n"
	put(t, "rtly.lock", locked)

	code, said, errText := runCLI(t, cmdLock)

	out := said + errText
	if code != 1 || !strings.Contains(out, "from a newer rtly, update with rtly self update") {
		t.Errorf("exit %d: %s", code, out)
	}

	if got := readText(t, "rtly.lock"); got != locked {
		t.Errorf("rtly.lock changed:\n%s", got)
	}
}

func TestARebuiltLockNamesWhatChanged(t *testing.T) { //nolint:paralleltest // t.Chdir
	oneHub(t)
	mustRun(t, cmdAdd, libName)

	locked := readText(t, "rtly.lock")
	put(t, "rtly.lock", strings.Replace(locked, ver100, "0.0.9", 1)+"<<<<<<< HEAD\n")

	out := mustRun(t, cmdLock)
	if !strings.Contains(out, "0.0.9 to "+ver100) {
		t.Error(out)
	}

	err := os.WriteFile("rtly.lock", []byte(locked+"junk\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	out = mustRun(t, cmdLock)
	if !strings.Contains(out, "same versions") {
		t.Error(out)
	}
}
