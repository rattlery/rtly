package main

import (
	"context"
	"runtime"

	"github.com/rattlery/rtly/internal/toolchain"
)

func toolchainCmd(ctx context.Context, deps env, args []string) error {
	if args[0] != "install" {
		return usageError(
			"unknown toolchain command " + args[0] + ". Usage: rtly toolchain install [version]",
		)
	}

	version := ""
	if len(args) > 1 {
		version = args[1]
	}

	root, err := toolchain.DefaultRoot()
	if err != nil {
		return err //nolint:wrapcheck // worded by toolchain
	}

	return toolchain.Install(ctx, &toolchain.Options{ //nolint:wrapcheck // worded by toolchain
		HTTP:     nil,
		Verifier: toolchain.Sigstore{},
		Out:      deps.stdout,
		Base:     toolchain.DefaultBase,
		Version:  version,
		Root:     root,
		Cpuinfo:  "/proc/cpuinfo",
		GOOS:     runtime.GOOS,
		GOARCH:   runtime.GOARCH,
	})
}
