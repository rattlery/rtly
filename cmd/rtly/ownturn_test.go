package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/projlock"
)

//nolint:gocritic // the context and what was started
func ownProgram(t *testing.T) (context.Context, *string) {
	t.Helper()

	_, ctx := installSetup(t, "")
	started := new(string)
	ctx = context.WithValue(ctx, launchKey{}, func(path string, _, _ []string) error {
		*started = path

		return nil
	})

	rtlyIn(ctx, t, exitOK, cmdNew, ownApp, flagBin)
	t.Chdir(ownApp)

	return labelled(ctx, t, nil, "//:"+ownApp), started
}

func TestOwnProjectWaitsItsTurn(t *testing.T) { //nolint:paralleltest // t.Chdir
	ctx, _ := ownProgram(t)
	lockFile := filepath.FromSlash(projectLockPath)

	release, err := projlock.Take(t.Context(), lockFile, "rtly add", func(string) {})
	if err != nil {
		t.Fatal(err)
	}

	for _, command := range []string{cmdRun, cmdBuild} {
		limited, stop := context.WithTimeout(ctx, 4*time.Second)

		var out strings.Builder

		code := run(limited, []string{command}, strings.NewReader(""), &out, &out)

		stop()

		if code == exitOK || !strings.Contains(out.String(), "waiting for rtly add") {
			t.Error(command, code, out.String())
		}
	}

	release()

	free := func(string) {
		limited, stop := context.WithTimeout(t.Context(), time.Second)
		defer stop()

		held, err := projlock.Take(limited, lockFile, "rtly add", func(string) {})
		if err != nil {
			t.Error("the lock is held during the build:", err)

			return
		}

		held()
	}

	for _, command := range []string{cmdRun, cmdBuild} {
		rtlyIn(labelled(ctx, t, free, "//:"+ownApp), t, exitOK, command)
	}
}

func TestOwnProjectLeavesAnUnusableCache(t *testing.T) { //nolint:paralleltest // t.Chdir
	ctx, _ := ownProgram(t)

	err := os.RemoveAll(bazel.CacheDir())
	if err != nil {
		t.Fatal(err)
	}

	put(t, filepath.Join(bazel.CacheDir(), "ac"), "a file, not a folder")

	for _, command := range []string{cmdRun, cmdBuild} {
		fake := fakeOf(ctx, t)
		build := fake.build

		var built []string

		fake.build = func(ctx context.Context, root string, args ...string) error {
			built = args

			return build(ctx, root, args...)
		}

		out := rtlyIn(context.WithValue(ctx, builderKey{}, fake), t, exitOK, command)
		has(t, out, "Warning: cannot use "+bazel.CacheShown)

		if !strings.Contains(strings.Join(built, " "), "--disk_cache= ") {
			t.Fatal(command, built)
		}
	}
}
