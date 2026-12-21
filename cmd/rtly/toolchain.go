package main

import (
	"context"
	"runtime"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
)

const toolchainUsage = "Usage: rtly toolchain install [--json] | rtly toolchain pin <version>"

func toolchainCmd(ctx context.Context, deps env, args []string) error {
	switch args[0] {
	case "install":
		return toolchainInstall(ctx, deps, args[1:])
	case "pin":
		return toolchainPin(deps, args[1:])
	}

	return usageError("unknown toolchain command " + args[0] + ". " + toolchainUsage)
}

func toolchainPin(deps env, args []string) error {
	if len(args) != 1 || !config.ValidVersion(args[0]) {
		return usageError(toolchainUsage)
	}

	_, err := fetch.ParseSpec(toolchain.Package + "@" + args[0])
	if err != nil {
		return usageError(args[0] + " is not a toolchain version: use x.y.z, such as 0.1.0")
	}

	err = config.SetToolchain(".", args[0])
	if err != nil {
		return err //nolint:wrapcheck // worded by config
	}

	say.Printf(deps.stdout, "Pinned the toolchain to %s in %s.\n", args[0], config.FileName)

	return nil
}

func toolchainInstall(ctx context.Context, deps env, args []string) error {
	asJSON := false

	for _, arg := range args {
		if arg != "--json" {
			return usageError(toolchainUsage)
		}

		asJSON = true
	}

	root, err := toolchain.DefaultRoot()
	if err != nil {
		return err //nolint:wrapcheck // worded by toolchain
	}

	cfg, err := config.Load(".")
	if err != nil {
		return err //nolint:wrapcheck // worded by config
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	return toolchain.Install(ctx, &toolchain.Options{ //nolint:wrapcheck // worded by toolchain
		Hub:     client,
		Out:     deps.stdout,
		Dir:     ".",
		Root:    root,
		Pin:     cfg.Toolchain,
		Cpuinfo: "/proc/cpuinfo",
		GOOS:    runtime.GOOS,
		GOARCH:  runtime.GOARCH,
		JSON:    asJSON,
	})
}
