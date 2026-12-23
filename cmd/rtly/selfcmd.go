package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/rtly/internal/root"
	"github.com/rattlery/rtly/internal/selfupdate"
)

func releaseBase() string {
	base := os.Getenv("RTLY_RELEASES")
	if base == "" {
		return selfupdate.DefaultBase
	}

	return base
}

func selfCmd(ctx context.Context, deps env, args []string) error {
	if args[0] != cmdUpdate {
		return usageError("unknown self command " + args[0] + ". Usage: rtly self update")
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
