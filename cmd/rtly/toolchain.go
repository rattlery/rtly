package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
)

const toolchainUsage = "Usage: rtly toolchain install [--json] | rtly toolchain pin <version>"

func toolchainCmd(ctx context.Context, deps env, args []string) error {
	switch args[0] {
	case wordInstall:
		return toolchainInstall(ctx, deps, args[1:])
	case wordPin:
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
		return usageError(args[0] + " is not a toolchain version: use x.y.z, such as 0.1.1")
	}

	err = config.SetToolchain(".", args[0])
	if err != nil {
		return err //nolint:wrapcheck // worded by config
	}

	say.Printf(deps.stdout, "Pinned the toolchain to %s in %s.\n", args[0], config.FileName)

	return nil
}

func toolchainScope(start, root string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", usageError(err.Error())
	}

	for {
		for _, name := range []string{config.FileName, pack.ManifestFile} {
			_, statErr := os.Stat(filepath.Join(dir, name))
			if !errors.Is(statErr, fs.ErrNotExist) {
				return dir, nil
			}
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return root, nil
		}

		dir = parent
	}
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

	dir, err := toolchainScope(".", root)
	if err != nil {
		return err
	}

	cfg, err := config.Load(dir)
	if err != nil {
		return err //nolint:wrapcheck // worded by config
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	err = toolchain.Install(ctx, &toolchain.Options{
		Search:        os.Getenv("PATH"),
		NeedsOverride: claims.NeedsOverride("."),

		Hub:     client,
		Out:     deps.stdout,
		Dir:     dir,
		Root:    root,
		Pin:     cfg.Toolchain,
		Cpuinfo: "/proc/cpuinfo",
		GOOS:    runtime.GOOS,
		GOARCH:  runtime.GOARCH,
		JSON:    asJSON,
	})
	if err != nil {
		return err //nolint:wrapcheck // worded by toolchain
	}

	if note := claims.ToolchainNote(exec.LookPath); note != "" {
		deps.errlog.Println(note)
	}

	return nil
}
