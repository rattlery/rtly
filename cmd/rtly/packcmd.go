package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
)

const packUsage = "Usage: rtly pack --out <folder> --name github.com/owner/name --version V --description T " +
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
		flagDescription: &opts.Description,
		flagLicense:     &opts.License,
		flagToolchain:   &opts.Toolchain,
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

		if args[idx] == flagKeywords && idx+1 < len(args) {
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

func moduleIfIgnored(dir string) []string {
	if pack.Ignored(dir, moduleFile) {
		return []string{moduleFile}
	}

	return nil
}

func warnHomePaths(deps env, path string) error {
	archive, err := os.ReadFile(path) //nolint:gosec // the archive just written
	if err != nil {
		return fmt.Errorf("read archive: %w", err)
	}

	_, private, err := archiveFiles(archive)
	warn(deps, private)

	return err
}

func packCmd(ctx context.Context, deps env, args []string) error {
	got := parsePack(args)
	if !got.completed {
		return usageError(packUsage)
	}

	got.opts.Name = fetch.FromAddress(got.opts.Name)

	err := typedInFull(ctx, got.dir, got.opts.Name)
	if err != nil {
		return err
	}

	fetchDepsAlone(ctx, deps, cmdPack, got.dir)

	got.opts.Released = func(packed *pack.Result) bool { return isReleased(ctx, deps, packed) }

	err = initman.Bundle(ctx, got.dir, got.out, got.date, got.opts)
	if err != nil {
		return err //nolint:wrapcheck // worded by initman
	}

	say.Printf(deps.stdout, "Wrote %s and %s in %s\n",
		initman.ArchiveFile, initman.ClaimsFile, got.out)

	if got.opts.LeftOut != "" {
		say.Printf(deps.stdout, "%s\n", got.opts.LeftOut)
	}

	err = warnHomePaths(deps, filepath.Join(got.out, initman.ArchiveFile))
	if err != nil {
		return err
	}

	warn(deps, got.opts.Notes)
	listing, _ := pack.NewListing(got.dir).Without(got.out, initman.ArchiveFile, initman.ClaimsFile)
	warn(deps, listing.Notes(moduleIfIgnored(got.dir)...))
	warn(deps, depWarnings(ctx, listing))
	warn(deps, leftOutWarnings(got.dir))

	claimed, err := os.ReadFile(filepath.Join(got.out, initman.ClaimsFile))
	if err != nil {
		return fmt.Errorf("read claims: %w", err)
	}

	if note := claims.CutNote(claimed); note != "" {
		say.Printf(deps.stdout, "%s\n", note)
	}

	if got.folder != "" {
		warn(deps, []string{"--package no longer narrows the claims: every rattle_library that " +
			"can be read is claimed, as on the hub"})
	}

	if !got.opts.Prebuilt {
		unclaimed := claims.Warnings(got.dir)
		if warning := claims.Unclaimed(got.dir); warning != "" {
			unclaimed = append(unclaimed, warning)
		}

		warn(deps, unclaimed)
		warn(deps, waysOn(ctx, deps, got.dir, unclaimed))
	}

	return nil
}
