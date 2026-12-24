package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/projlock"
)

func TestAFailedRunLeavesAnEmptyFolderEmpty(t *testing.T) {
	oneHub(t)
	t.Chdir(t.TempDir())

	runCLI(t, cmdAdd, "github.com/rattlery/nothere")

	left, err := os.ReadDir(".")
	if err != nil || len(left) != 0 {
		t.Error(left, err)
	}
}

func TestOnlyAChangeWaitsForAnotherRtly(t *testing.T) { //nolint:paralleltest // t.Chdir
	oneHub(t)
	mustRun(t, cmdAdd, libName)

	release, err := projlock.Take(t.Context(), projectLockPath, "rtly add", func(string) {})
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()

	mustRun(t, cmdList)
	mustRun(t, cmdLock, flagCheck)

	if took := time.Since(start); took > time.Second {
		t.Error("a read waited", took)
	}

	time.AfterFunc(3500*time.Millisecond, release)

	code, out, errText := runCLI(t, cmdRemove, libName)
	if code != exitOK || !strings.Contains(errText, "waiting for rtly add (process ") {
		t.Error(code, out, errText)
	}
}
