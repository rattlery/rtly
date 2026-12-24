package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/projlock"
	"github.com/rattlery/rtly/internal/say"
)

const projectLockPath = ".rtly/project.lock"

func tendedAlone(ctx context.Context, args []string, stderr io.Writer, run func() error) error {
	if changesProject(args) {
		release, err := projlock.Take(
			ctx, filepath.FromSlash(projectLockPath), "rtly "+args[0],
			func(holder string) { say.Printf(stderr, "waiting for %s in this folder\n", holder) },
		)
		if err != nil {
			return err //nolint:wrapcheck // worded by projlock
		}

		defer release()
	}

	return tended(args, stderr, run)
}

func changesProject(args []string) bool {
	switch {
	case args[0] == cmdInit:
		return true
	case args[0] == cmdToolchain:
		return len(args) > 1 && args[1] == wordPin
	case !mayInstall(args):
		return false
	case args[0] == cmdAdd:
		return true
	}

	// The others fail outside a project, and leave nothing behind there.
	return slices.ContainsFunc([]string{config.FileName, lock.FileName}, func(name string) bool {
		_, err := os.Stat(name)

		return err == nil
	})
}
