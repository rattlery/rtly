package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
	"golang.org/x/sync/errgroup"
)

const (
	maxFlagArgs   = 2
	diffArgs      = 3
	noOverride    = -1
	flagCooldown  = "--cooldown"
	flagNow       = "--now"
	flagDryRun    = "--dry-run"
	maxUpdateArgs = 4
	parallel      = 6
)

type updateMode int

const (
	applyUpdate updateMode = iota
	previewUpdate
)

type cooldownOpts struct {
	rest  []string
	hours int
}

func parseCooldown(name string, args []string) (cooldownOpts, error) {
	opts := cooldownOpts{rest: nil, hours: noOverride}

	for len(args) > 0 {
		arg := args[0]
		args = args[1:]

		if arg == flagNow {
			opts.hours = 0

			continue
		}

		value, isFlag := strings.CutPrefix(arg, flagCooldown+"=")

		if arg == flagCooldown {
			if len(args) == 0 {
				return opts, usageError(
					flagCooldown + " needs a number of hours, such as --cooldown 24",
				)
			}

			value, args, isFlag = args[0], args[1:], true
		}

		if !isFlag {
			if strings.HasPrefix(arg, "-") {
				entry, _ := docFor(name)

				return opts, usageError(
					fmt.Sprintf("unknown flag %s. Usage: %s", arg, entry.usageLine()),
				)
			}

			opts.rest = append(opts.rest, arg)

			continue
		}

		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 0 {
			return opts, usageError(flagCooldown + " takes a whole number of hours, 0 or more")
		}

		opts.hours = parsed
	}

	return opts, nil
}

func updateCmd(ctx context.Context, deps env, args []string) error {
	mode := applyUpdate
	if slices.Contains(args, flagDryRun) {
		mode = previewUpdate
	}

	args = slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == flagDryRun })

	opts, err := parseCooldown(cmdUpdate, args)
	if err != nil {
		return err
	}

	pkgs, err := lockedTargets(opts.rest)
	if err != nil {
		return err
	}

	if len(pkgs) == 0 {
		say.Printf(deps.stdout, "No packages in rtly.lock: nothing to update.\n")

		return nil
	}

	client, err := cooldownClient(deps, opts.hours)
	if err != nil {
		return err
	}

	warm(ctx, client, pkgs)

	return updateAll(ctx, deps, client, pkgs, mode)
}

func updateAll(
	ctx context.Context, deps env, client *fetch.Client, pkgs []lock.Package, mode updateMode,
) error {
	updated, held := 0, 0

	for _, pkg := range pkgs {
		changed, upErr := updateOne(ctx, deps, client, &pkg, mode)

		heldErr, isHeld := errors.AsType[*fetch.HeldError](upErr)
		if isHeld {
			if fetch.IsNewer(heldErr.Version, pkg.Version) {
				held++

				say.Printf(deps.stdout, "%s\n", heldErr.Hold())
			}

			continue
		}

		if upErr != nil {
			return upErr
		}

		if changed {
			updated++
		}
	}

	if updated == 0 && held == 0 {
		say.Printf(deps.stdout, "Up to date: nothing newer to install.\n")
	}

	if mode == previewUpdate && updated > 0 {
		say.Printf(deps.stdout, "Dry run: nothing was changed.\n")
	}

	return nil
}

func cooldownClient(deps env, hours int) (*fetch.Client, error) {
	client, err := newFetch(deps)
	if err != nil {
		return nil, err
	}

	client.Cooldown, err = fetch.CooldownFor(".", hours)
	if err != nil {
		return nil, err //nolint:wrapcheck // worded by fetch
	}

	client.Reuse = true

	return client, nil
}

// warm fetches in parallel what the ordered loop after it reads from the client's memory.
func warm(ctx context.Context, client *fetch.Client, pkgs []lock.Package) {
	notes := client.Notes
	client.Notes = nil

	defer func() { client.Notes = notes }()

	var group errgroup.Group

	group.SetLimit(parallel)

	for _, pkg := range pkgs {
		group.Go(func() error {
			owner, name, _ := strings.Cut(pkg.Name, "/")
			spec := fetch.Spec{Owner: owner, Name: name, Version: ""}

			pick, err := client.Resolve(ctx, ".", spec)
			if err == nil && fetch.IsNewer(pick.Version, pkg.Version) {
				_, err = compare(ctx, client, spec, pkg.Version, pick.Version)
			}

			return err //nolint:wrapcheck // dropped, the ordered loop reports it
		})
	}

	_ = group.Wait() //nolint:errcheck // the ordered loop meets the same errors
}

func lockedTargets(rest []string) ([]lock.Package, error) {
	if len(rest) > 1 {
		entry, _ := docFor(cmdUpdate)

		return nil, usageError(extraMessage(entry))
	}

	file, err := lock.Read(".")
	if err != nil {
		return nil, fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	return updateTargets(file, rest)
}

func updateTargets(file lock.File, rest []string) ([]lock.Package, error) {
	if len(rest) == 0 {
		return file.Packages, nil
	}

	spec, err := fetch.ParseSpec(rest[0])
	if err != nil {
		return nil, usageError(err.Error())
	}

	if spec.Version != "" {
		return nil, usageError(
			"update takes a package without a version: rtly update " + spec.Full(),
		)
	}

	pkg, found := file.Find(spec.Full())
	if !found {
		return nil, usageError(spec.Full() + " is not in rtly.lock: run rtly add " + spec.Full())
	}

	return []lock.Package{pkg}, nil
}

func updateOne(
	ctx context.Context,
	deps env,
	client *fetch.Client,
	pkg *lock.Package,
	mode updateMode,
) (bool, error) {
	owner, name, _ := strings.Cut(pkg.Name, "/")
	spec := fetch.Spec{Owner: owner, Name: name, Version: ""}

	pick, err := client.Resolve(ctx, ".", spec)
	if err != nil {
		return false, err //nolint:wrapcheck // worded by fetch
	}

	if pick.Note != "" {
		say.Printf(deps.stdout, "Note: %s\n", pick.Note)
	}

	if !fetch.IsNewer(pick.Version, pkg.Version) {
		return false, nil
	}

	changes, err := compare(ctx, client, spec, pkg.Version, pick.Version)
	if err != nil {
		return false, err
	}

	verb := "Would update"

	if mode == applyUpdate {
		_, err = client.AddTree(ctx, ".", pkg.Name+"@"+pick.Version, false)
		if err != nil {
			return false, err //nolint:wrapcheck // worded by fetch
		}

		verb = "Updated"
	}

	say.Printf(deps.stdout, "%s %s %s to %s\n", verb, pkg.Name, pkg.Version, pick.Version)

	if mode == applyUpdate {
		printNotices(ctx, deps, client, pkg.Name, pick.Version)
	}

	if diff.Weaker(changes) > 0 {
		say.Printf(
			deps.stdout,
			"Warning: %s %s weakens a contract (%d changes). See them with rtly diff %s %s %s\n",
			pkg.Name, pick.Version, diff.Weaker(changes), pkg.Name, pkg.Version, pick.Version,
		)
	}

	return true, nil
}

func compare(
	ctx context.Context, client *fetch.Client, spec fetch.Spec, before, after string,
) ([]diff.Change, error) {
	spec.Version = before

	old, err := client.Claims(ctx, spec)
	if err != nil {
		return nil, err //nolint:wrapcheck // worded by fetch
	}

	spec.Version = after

	now, err := client.Claims(ctx, spec)
	if err != nil {
		return nil, err //nolint:wrapcheck // worded by fetch
	}

	return diff.Compare(&old, &now), nil
}

func diffCmd(ctx context.Context, deps env, args []string) error {
	args, asJSON := takeJSON(args)
	if len(args) != diffArgs {
		entry, _ := docFor(cmdDiff)

		return usageError(missingMessage(entry))
	}

	base, err := fetch.ParseSpec(args[0])
	if err != nil {
		return usageError(err.Error())
	}

	if base.Version != "" {
		return usageError(
			"diff takes a package and two versions: rtly diff " + base.Full() + " <old> <new>",
		)
	}

	for _, version := range args[1:] {
		_, err = fetch.ParseSpec(base.Full() + "@" + version)
		if err != nil {
			return usageError(err.Error())
		}
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	changes, err := compare(ctx, client, base, args[1], args[2])
	if err != nil {
		return err
	}

	if asJSON {
		return printJSON(deps.stdout, diffAsJSON(base.Full(), args[1], args[2], changes))
	}

	say.Printf(deps.stdout, "%s", diff.Format(base.Full(), args[1], args[2], changes))

	return nil
}
