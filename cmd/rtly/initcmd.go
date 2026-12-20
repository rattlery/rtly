package main

import (
	"context"
	"strings"

	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/say"
)

const initUsage = "init needs --version, --description, --license and --toolchain. " +
	"Usage: rtly init --version V --description T --license L --toolchain H [--name owner/name] [dir]"

func parseInit(args []string) (*initman.Options, string, bool) {
	opts := new(initman.Options)

	dir, seenDir := ".", false

	targets := map[string]*string{
		"--name": &opts.Name, flagVersion: &opts.Version, "--description": &opts.Description,
		"--license": &opts.License, "--toolchain": &opts.Toolchain,
	}

	for idx := 0; idx < len(args); idx++ {
		if target, ok := targets[args[idx]]; ok {
			if idx+1 >= len(args) {
				return opts, dir, false
			}

			idx++
			*target = args[idx]

			continue
		}

		if seenDir || strings.HasPrefix(args[idx], "-") {
			return opts, dir, false
		}

		dir, seenDir = args[idx], true
	}

	complete := opts.Version != "" && opts.Description != "" &&
		opts.License != "" && opts.Toolchain != ""

	return opts, dir, complete
}

func initCmd(ctx context.Context, deps env, args []string) error {
	opts, dir, ok := parseInit(args)
	if !ok {
		return usageError(initUsage)
	}

	_, err := initman.Write(ctx, dir, opts)
	if err != nil {
		return err //nolint:wrapcheck // worded by initman
	}

	say.Printf(deps.stdout, "Wrote rattlery.json in %s\n", dir)

	return nil
}
