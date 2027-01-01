package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/rtly/internal/root"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/selfupdate"
	"github.com/rattlery/rtly/internal/winstall"
)

func releaseBase() string {
	base := os.Getenv("RTLY_RELEASES")
	if base == "" {
		return selfupdate.DefaultBase
	}

	return base
}

func selfCheck(ctx context.Context, deps env) error {
	lookup, cancel := context.WithTimeout(ctx, releaseWait)
	defer cancel()

	latest, err := selfupdate.Latest(lookup, releaseBase())
	if err != nil {
		return err //nolint:wrapcheck // worded by selfupdate
	}

	current := buildVersion()
	if !selfupdate.Newer(latest, current) {
		say.Printf(deps.stdout, "rtly %s is the newest version. You run %s.\n", latest, current)

		return nil
	}

	say.Printf(deps.stdout, "%s\n", newerText(latest, current))

	return nil
}

func recordVersion(deps env, path, version string) {
	place, err := winstall.Default()
	if err == nil {
		err = place.Updated(path, version)
	}

	if err != nil && runtime.GOOS == osWindows {
		say.Printf(deps.stdout, "Warning: the Windows app entry could not be written: %v\n", err)
	}
}

func selfPath() (string, error) {
	path, err := os.Executable()
	if err == nil {
		path, err = filepath.EvalSymlinks(path)
	}

	if err != nil {
		return "", refuse("cannot find the rtly program on disk: " + err.Error())
	}

	return path, nil
}

func selfPlacement(deps env, command string) error {
	path, err := selfPath()
	if err != nil {
		return err
	}

	place, err := winstall.Default()
	if err == nil && command == cmdInstall {
		err = place.Install(deps.stdout, path, buildVersion())
	} else if err == nil {
		err = place.Uninstall(deps.stdout, path)
	}

	if errors.Is(err, winstall.ErrNotOurs) {
		// Both are kept: the exit code of a refusal, and what windowsUninstall stops on.
		return fmt.Errorf("%w%.0w", refuse(err.Error()), err)
	}

	if err != nil {
		return refuse(err.Error())
	}

	return nil
}

const osWindows = "windows"

func selfCmd(ctx context.Context, deps env, args []string) error {
	if args[0] == cmdUninstall && runtime.GOOS != osWindows {
		return selfUninstall(ctx, deps, args[1:])
	}

	return selfRun(ctx, deps, args)
}

func selfUninstall(ctx context.Context, deps env, args []string) error {
	path, err := selfPath()
	if err != nil {
		return err
	}

	return selfRemove(ctx, deps, path, args)
}

func selfRun(ctx context.Context, deps env, args []string) error {
	if len(args) == 1 && args[0] == cmdInstall {
		return selfPlacement(deps, args[0])
	}

	if args[0] == cmdUninstall {
		return windowsUninstall(ctx, deps, args[1:], func() error {
			return selfPlacement(deps, cmdUninstall)
		})
	}

	check := slices.Equal(args[1:], []string{flagCheck})
	if args[0] != cmdUpdate || len(args) > 1 && !check {
		return usageError("unknown self command " + strings.Join(args, " ") +
			". Usage: rtly self update [--check], rtly self install or rtly self uninstall")
	}

	if check {
		return selfCheck(ctx, deps)
	}

	path, err := selfPath()
	if err != nil {
		return err
	}

	key, err := root.Builtin()
	if err != nil {
		return refuse(err.Error())
	}

	return selfupdate.Run(ctx, &selfupdate.Options{ //nolint:wrapcheck // worded by selfupdate
		HTTP:     nil,
		Out:      deps.stdout,
		Progress: deps.progress,
		Base:     releaseBase(),
		Version:  buildVersion(),
		Path:     path,
		GOOS:     runtime.GOOS,
		GOARCH:   runtime.GOARCH,
		Keys:     []hybrid.PublicKey{key},
		OnDisk:   func(version string) { recordVersion(deps, path, version) },
	})
}
