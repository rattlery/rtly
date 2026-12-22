package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/say"
)

const packUsage = "Usage: rtly pack --out <folder> --name owner/name --version V --description T " +
	"[--keywords a,b] --license L --toolchain H [--date YYYY-MM-DD] [--package folder] [--prebuilt] [dir]"

const flagPrebuilt = "--prebuilt"

type packArgs struct {
	opts      *initman.Options
	dir, out  string
	date      string
	folder    string
	completed bool
}

func parsePack(args []string) packArgs {
	got := packArgs{
		opts:      new(initman.Options),
		dir:       ".",
		out:       "",
		date:      "",
		folder:    "",
		completed: false,
	}
	opts := got.opts

	targets := map[string]*string{
		flagName:        &opts.Name,
		flagVersion:     &opts.Version,
		"--description": &opts.Description,
		"--license":     &opts.License,
		"--toolchain":   &opts.Toolchain,
		"--out":         &got.out,
		"--date":        &got.date,
		"--package":     &got.folder,
	}

	seenDir := false

	for idx := 0; idx < len(args); idx++ {
		if args[idx] == flagPrebuilt {
			opts.Prebuilt = true

			continue
		}

		if args[idx] == "--keywords" && idx+1 < len(args) {
			idx++
			opts.Keywords = initman.ParseKeywords(args[idx])

			continue
		}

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

func (got *packArgs) complete() bool {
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

	err := initman.Bundle(ctx, got.dir, got.out, got.date, got.folder, got.opts)

	if several, ok := errors.AsType[*claims.AmbiguousError](err); ok {
		return fmt.Errorf("%w\nRerun with one of:\n%s", err, rerun(args, several.Folders))
	}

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

func rerun(args, folders []string) string {
	lines := make([]string, 0, len(folders))

	for _, folder := range folders {
		parts := append(slices.Clone(args), "--package", folder)
		lines = append(lines, "  rtly pack "+strings.Join(parts, " "))
	}

	return strings.Join(lines, "\n")
}
