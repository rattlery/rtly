package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/rtly/internal/root"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/selfupdate"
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

func selfCmd(ctx context.Context, deps env, args []string) error {
	check := slices.Equal(args[1:], []string{flagCheck})
	if args[0] != cmdUpdate || len(args) > 1 && !check {
		return usageError("unknown self command " + strings.Join(args, " ") +
			". Usage: rtly self update [--check]")
	}

	if check {
		return selfCheck(ctx, deps)
	}

	path, err := os.Executable()
	if err == nil {
		path, err = filepath.EvalSymlinks(path)
	}

	if err != nil {
		return refuse("cannot find the rtly program on disk: " + err.Error())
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
	})
}
