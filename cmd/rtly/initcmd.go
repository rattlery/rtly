package main

import (
	"context"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/say"
)

const initUsage = "Usage: rtly init [--ci] [--name owner/name] [--version V] [--description T] " +
	"[--keywords a,b] [--license L] [--toolchain H] [dir]"

func parseInit(args []string) (*initman.Options, string, bool) {
	opts := new(initman.Options)

	dir, seenDir := ".", false

	targets := map[string]*string{
		flagName: &opts.Name, flagVersion: &opts.Version, "--description": &opts.Description,
		"--license": &opts.License, "--toolchain": &opts.Toolchain,
	}

	for idx := 0; idx < len(args); idx++ {
		if args[idx] == "--ci" {
			opts.CI = true

			continue
		}

		if args[idx] == "--keywords" && idx+1 < len(args) {
			idx++
			opts.Keywords = initman.ParseKeywords(args[idx])

			continue
		}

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

	return opts, dir, true
}

func initCmd(ctx context.Context, deps env, args []string) error {
	opts, dir, ok := parseInit(args)
	if !ok {
		return usageError(initUsage)
	}

	err := initman.Infer(ctx, dir, opts)
	if err != nil {
		return err //nolint:wrapcheck // worded by initman
	}

	_, err = initman.Write(ctx, dir, opts)
	if err != nil {
		return err //nolint:wrapcheck // worded by initman
	}

	say.Printf(
		deps.stdout,
		"Wrote rattlery.json in %s\n  name     %s\n  version  %s\n  licence  %s\n  toolchain %s\n",
		dir,
		opts.Name,
		opts.Version,
		opts.License,
		opts.Toolchain,
	)

	for _, line := range claims.Detect(dir) {
		say.Printf(deps.stdout, "  claims   %s\n", line)
	}

	if !opts.CI {
		return nil
	}

	path, err := initman.WriteCI(dir, opts.Host)
	if err != nil {
		return err //nolint:wrapcheck // worded by initman
	}

	say.Printf(deps.stdout, "Wrote %s\n", path)

	return nil
}
