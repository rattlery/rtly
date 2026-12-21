package main

import (
	"context"
	"runtime"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/toolchain"
)

const toolchainUsage = "Usage: rtly toolchain install [--json]"

func toolchainCmd(ctx context.Context, deps env, args []string) error {
	if args[0] != "install" {
		return usageError("unknown toolchain command " + args[0] + ". " + toolchainUsage)
	}

	asJSON := false

	for _, arg := range args[1:] {
		if arg != "--json" {
			return usageError(toolchainUsage)
		}

		asJSON = true
	}

	root, err := toolchain.DefaultRoot()
	if err != nil {
		return err //nolint:wrapcheck // worded by toolchain
	}

	client, err := fetch.New(deps.client.Base)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	return toolchain.Install(ctx, &toolchain.Options{ //nolint:wrapcheck // worded by toolchain
		HTTP:    nil,
		Hub:     client,
		Out:     deps.stdout,
		Root:    root,
		Cpuinfo: "/proc/cpuinfo",
		GOOS:    runtime.GOOS,
		GOARCH:  runtime.GOARCH,
		JSON:    asJSON,
	})
}
