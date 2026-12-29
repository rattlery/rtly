package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/lsp"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/projlock"
	"github.com/rattlery/rtly/internal/say"
)

const projectLockPath = ".rtly/project.lock"

// waiting ends the wait for another rtly, and nothing that has begun.
func tendedAlone(
	ctx, waiting context.Context, args []string, stderr io.Writer, run func() error,
) error {
	if changesProject(args) {
		release, err := projlock.Take(
			waiting,
			filepath.Join(changedFolder(args), filepath.FromSlash(projectLockPath)),
			"rtly "+args[0],
			func(holder string) { say.Printf(stderr, "waiting for %s in this folder\n", holder) },
		)
		if waiting.Err() != nil && ctx.Err() == nil {
			release()

			return lsp.ErrStoppedWaiting
		}

		if err != nil {
			return err //nolint:wrapcheck // worded by projlock
		}

		defer release()
	}

	return tended(args, stderr, run)
}

// changedFolder is the folder a command changes, which only init can name.
func changedFolder(args []string) string {
	if args[0] != cmdInit {
		return "."
	}

	rest := slices.DeleteFunc(
		slices.Clone(args[1:]),
		func(arg string) bool { return arg == flagUpdateCI },
	)

	_, dir, err := parseInit(rest)
	if err != nil {
		return "."
	}

	return dir
}

func fetchDepsAlone(ctx context.Context, deps env, command, dir string) {
	_, err := os.Stat(filepath.Join(dir, lock.FileName))
	if err != nil {
		return
	}

	release, err := projlock.Take(
		ctx,
		filepath.Join(dir, filepath.FromSlash(projectLockPath)),
		"rtly "+command,
		func(holder string) { say.Printf(deps.errlog.Writer(), "waiting for %s in %s\n", holder, dir) },
	)
	if err != nil {
		warn(deps, []string{err.Error()})

		return
	}

	defer release()

	fetchDeps(ctx, deps, dir)
}

func changesProject(args []string) bool {
	switch {
	case args[0] == cmdInit:
		return true
	case args[0] == cmdBump:
		return anyHere(pack.ManifestFile, moduleFile)
	case args[0] == cmdToolchain:
		return len(args) > 1 && args[1] == wordPin
	case !mayInstall(args):
		return false
	case args[0] == cmdAdd:
		return true
	}

	// The others fail outside a project, and leave nothing behind there.
	return anyHere(config.FileName, lock.FileName)
}

func anyHere(names ...string) bool {
	return slices.ContainsFunc(names, func(name string) bool {
		_, err := os.Stat(name)

		return err == nil
	})
}
