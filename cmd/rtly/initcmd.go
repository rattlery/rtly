package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/selfupdate"
)

const (
	releaseWait  = 30 * time.Second
	flagUpdateCI = "--update-ci"
)

const initUsage = "Usage: rtly init [--ci] [--update-ci] [--name owner/name] [--version V] [--description T] " +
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

// askMissing asks for what only the author knows, and tells whether anything was answered.
func askMissing(stdin io.Reader, out io.Writer, opts *initman.Options) bool {
	reader, answered := bufio.NewReader(stdin), false

	for _, field := range []struct {
		value *string
		ask   string
	}{
		{&opts.Name, "Name (owner/name)"},
		{&opts.Description, "Description"},
		{&opts.License, "Licence (SPDX, such as MIT or Apache-2.0)"},
	} {
		if *field.value != "" {
			continue
		}

		say.Printf(out, "%s: ", field.ask)

		line, err := reader.ReadString('\n')
		*field.value = strings.TrimSpace(line)
		answered = answered || *field.value != ""

		if err != nil {
			break
		}
	}

	return answered
}

func inferAsking(
	ctx context.Context,
	deps env,
	dir string,
	opts *initman.Options,
) error {
	err := initman.Infer(ctx, dir, opts)
	if errors.Is(err, initman.ErrMissing) && isConsole(deps.stdin) && isConsole(deps.stdout) &&
		askMissing(deps.stdin, deps.stdout, opts) {
		err = initman.Infer(ctx, dir, opts)
		opts.Notes = slices.Compact(opts.Notes)
	}

	return err //nolint:wrapcheck // already worded for the user
}

func noToolchain(err error) bool { return errors.Is(err, claims.ErrNoToolchain) }

func initFailed(deps env, toolchain string, ready claims.Readiness, err error) error {
	if errors.Is(err, claims.ErrNoToolchain) && slices.ContainsFunc(ready.Blockers, noToolchain) {
		warn(deps, ready.Warnings)

		return blockedError(ready.Blockers)
	}

	if !deps.canPublish && toolchain == "" {
		err = fmt.Errorf(
			"%w. The Rattle toolchain runs on x86-64 Linux only: run rtly init there once, "+
				"then commit rattlery.json",
			err,
		)
	}

	return withBlockers(deps, err, ready)
}

func initCmd(ctx context.Context, deps env, args []string) error {
	rest := slices.DeleteFunc(
		slices.Clone(args),
		func(arg string) bool { return arg == flagUpdateCI },
	)

	opts, dir, ok := parseInit(rest)
	if !ok {
		return usageError(initUsage)
	}

	ready := readiness(deps, dir, opts)

	err := inferAsking(ctx, deps, dir, opts)

	warn(deps, opts.Notes)

	if err == nil {
		_, err = initman.Write(ctx, dir, opts)
	}

	if err != nil {
		return initFailed(deps, opts.Toolchain, ready, err)
	}

	say.Printf(
		deps.stdout,
		"Wrote rattlery.json in %s\n  name     %s\n  version  %s\n  licence  %s\n  toolchain %s\n"+
			"  description %s\n",
		dir,
		opts.Name,
		opts.Version,
		opts.License,
		opts.Toolchain,
		opts.Description,
	)

	warn(deps, pack.Notes(dir))
	printReadiness(deps, dir, ready)
	warn(deps, depWarnings(dir))

	update := len(rest) < len(args)
	if !opts.CI && !update {
		return nil
	}

	write := initman.WriteCI
	if update {
		write = initman.UpdateCI
	}

	return writeCI(ctx, deps, dir, opts, write)
}

func writeCI(
	ctx context.Context, deps env, dir string, opts *initman.Options,
	write func(dir, host, release string) (string, error),
) error {
	lookup, cancel := context.WithTimeout(ctx, releaseWait)
	defer cancel()

	release, err := selfupdate.Latest(lookup, releaseBase())
	if err != nil {
		return err //nolint:wrapcheck // worded by selfupdate
	}

	path, err := write(dir, opts.Host, release)
	if err != nil {
		return err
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
