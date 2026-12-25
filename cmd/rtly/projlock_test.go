package main

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"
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

	waitsForLock(t, projectLockPath, func(ctx context.Context, errOut *lockBell) {
		start := time.Now()

		for _, args := range [][]string{{cmdList}, {cmdLock, flagCheck}} {
			code := run(ctx, args, strings.NewReader(""), io.Discard, errOut)
			if code != exitOK {
				t.Error(args, code, errOut.String())
			}
		}

		if took := time.Since(start); took > bellPatience/2 {
			t.Error("a read waited", took)
		}

		code := run(ctx, []string{cmdRemove, libName}, strings.NewReader(""), io.Discard, errOut)
		if code != exitOK {
			t.Error(code, errOut.String())
		}
	})
}
