package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/rattlery/rtly/internal/pack"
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

// Offline, only a remembered login shows that the owner is a person.
func orgNote(deps env, name string) {
	owner, _, _ := strings.Cut(name, "/")

	entry, ok := keep.Default(deps.client.Base).Load()
	if ok && strings.EqualFold(entry.Login, owner) {
		return
	}

	say.Printf(deps.stdout, "A laptop login publishes only under your own GitHub login: "+
		"if %s is an organisation, publish from CI (rtly init --ci).\n", owner)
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
) ([]string, error) {
	notes, err := initman.Infer(ctx, dir, opts)
	if errors.Is(err, initman.ErrMissing) && isConsole(deps.stdin) && isConsole(deps.stdout) &&
		askMissing(deps.stdin, deps.stdout, opts) {
		var more []string

		more, err = initman.Infer(ctx, dir, opts)
		notes = append(notes, more...)
	}

	return notes, err //nolint:wrapcheck // already worded for the user
}

func noToolchain(err error) bool { return errors.Is(err, claims.ErrNoToolchain) }

func initCmd(ctx context.Context, deps env, args []string) error {
	opts, dir, ok := parseInit(args)
	if !ok {
		return usageError(initUsage)
	}

	ready := readiness(deps, dir, opts)

	notes, err := inferAsking(ctx, deps, dir, opts)
	if err == nil {
		_, err = initman.Write(ctx, dir, opts)
	}

	if errors.Is(err, claims.ErrNoToolchain) && slices.ContainsFunc(ready.Blockers, noToolchain) {
		warn(deps, ready.Warnings)

		return blockedError(ready.Blockers)
	}

	if err != nil {
		return withBlockers(deps, err, ready)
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

	for _, note := range notes {
		say.Printf(deps.stdout, "Note: %s.\n", note)
	}

	warn(deps, pack.Notes(dir))
	printReadiness(deps, dir, ready)
	warn(deps, depWarnings(dir))

	if !opts.CI {
		orgNote(deps, opts.Name)

		return nil
	}

	path, err := initman.WriteCI(dir, opts.Host)
	if err != nil {
		return err //nolint:wrapcheck // worded by initman
	}

	say.Printf(deps.stdout, "Wrote %s\n", path)

	return nil
}
