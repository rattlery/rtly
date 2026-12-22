package main

import (
	"context"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/selfupdate"
)

const releaseWait = 30 * time.Second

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

	ready := readiness(deps, dir, opts)

	err := initman.Infer(ctx, dir, opts)

	warn(deps, opts.Notes)

	if err == nil {
		_, err = initman.Write(ctx, dir, opts)
	}

	if err != nil {
		return withBlockers(deps, err, ready)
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

	printReadiness(deps, dir, ready)
	warn(deps, depWarnings(dir))

	if !opts.CI {
		return nil
	}

	return writeCI(ctx, deps, dir, opts)
}

func writeCI(ctx context.Context, deps env, dir string, opts *initman.Options) error {
	lookup, cancel := context.WithTimeout(ctx, releaseWait)
	defer cancel()

	release, err := selfupdate.Latest(lookup, releaseBase())
	if err != nil {
		return err //nolint:wrapcheck // worded by selfupdate
	}

	path, err := initman.WriteCI(dir, opts.Host, release)
	if err != nil {
		return err //nolint:wrapcheck // worded by initman
	}

	say.Printf(deps.stdout, "Wrote %s\n", path)

	if prefix := initman.TagPrefix(dir); prefix != "" {
		say.Printf(
			deps.stdout,
			"A tag such as %sv%s publishes this package.\n",
			prefix,
			opts.Version,
		)
	}

	return nil
}
