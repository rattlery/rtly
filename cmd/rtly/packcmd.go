package main

import (
	"context"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/say"
)

const packUsage = "Usage: rtly pack --out <folder> --name owner/name --version V --description T " +
	"--license L --toolchain H [--date YYYY-MM-DD] [dir]"

type packArgs struct {
	opts      *initman.Options
	dir, out  string
	date      string
	completed bool
}

func parsePack(args []string) packArgs {
	got := packArgs{opts: new(initman.Options), dir: ".", out: "", date: "", completed: false}
	opts := got.opts

	targets := map[string]*string{
		"--name":        &opts.Name,
		flagVersion:     &opts.Version,
		"--description": &opts.Description,
		"--license":     &opts.License,
		"--toolchain":   &opts.Toolchain,
		"--out":         &got.out,
		"--date":        &got.date,
	}

	seenDir := false

	for idx := 0; idx < len(args); idx++ {
		if target, found := targets[args[idx]]; found {
			rest := args[idx+1:]
			if len(rest) == 0 {
				return got
			}

			*target = rest[0]
			idx++

			continue
		}

		if seenDir || strings.HasPrefix(args[idx], "-") {
			return got
		}

		got.dir, seenDir = args[idx], true
	}

	got.completed = got.complete()

	return got
}

func (got packArgs) complete() bool {
	opts := got.opts

	return !slices.Contains([]string{
		got.out, opts.Name, opts.Version, opts.Description, opts.License, opts.Toolchain,
	}, "")
}

func packCmd(ctx context.Context, deps env, args []string) error {
	got := parsePack(args)
	if !got.completed {
		return usageError(packUsage)
	}

	err := initman.Bundle(ctx, got.dir, got.out, got.date, got.opts)
	if err != nil {
		return err //nolint:wrapcheck // worded by initman
	}

	say.Printf(
		deps.stdout,
		"Wrote %s and %s in %s\n",
		initman.ArchiveFile,
		initman.ClaimsFile,
		got.out,
	)

	return nil
}
