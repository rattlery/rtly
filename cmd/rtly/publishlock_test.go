package main

import (
	"context"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/lock"
)

func TestPublishWaitsBeforeItInstallsDependencies(t *testing.T) { //nolint:paralleltest // t.Chdir
	allRepo(
		t,
		&allHub{sent: 0, refused: 0, unlogged: 0, released: nil, down: "", status: 0, lists: ""},
	)

	err := lock.Write(base, lock.File{Packages: nil})
	if err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{{flagDryRun, base}, {flagAll, flagDryRun}} {
		waitsForLock(t, base+"/"+projectLockPath, func(ctx context.Context, errOut *lockBell) {
			publishAsLinux(ctx, strings.NewReader(""), errOut, errOut, args...)
		})
	}
}
