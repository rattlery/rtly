package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/constraint"
	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
	"golang.org/x/mod/semver"
	"golang.org/x/sync/errgroup"
)

const (
	maxFlagArgs  = 2
	diffArgs     = 3
	flagCooldown = "--cooldown"
	flagNow      = "--now"
	flagDryRun   = "--dry-run"
	flagLatest   = "--latest"
	updatedKey   = "updated"
	parallel     = 6
)

type updateMode int

const (
	applyUpdate   updateMode = 0
	previewUpdate updateMode = 1
	latestUpdate  updateMode = 2
)

func dropWaitFlags(name string, args []string) ([]string, error) {
	var rest []string

	for len(args) > 0 {
		arg := args[0]
		args = args[1:]

		switch {
		case arg == flagNow || strings.HasPrefix(arg, flagCooldown+"="):
		case arg == flagCooldown:
			if len(args) > 0 {
				args = args[1:]
			}
		case strings.HasPrefix(arg, "-"):
			entry, _ := docFor(name)

			return nil, usageError(
				fmt.Sprintf("unknown flag %s. Usage: %s", arg, entry.usageLine()),
			)
		default:
			rest = append(rest, arg)
		}
	}

	return rest, nil
}

func updateCmd(ctx context.Context, deps env, args []string) error {
	mode := applyUpdate
	if slices.Contains(args, flagDryRun) {
		mode = previewUpdate
	}

	if slices.Contains(args, flagLatest) {
		mode |= latestUpdate
	}

	args = slices.DeleteFunc(slices.Clone(args), func(arg string) bool {
		return arg == flagDryRun || arg == flagLatest
	})

	rest, err := dropWaitFlags(cmdUpdate, args)
	if err != nil {
		return err
	}

	var pkgs []lock.Package

	if len(rest) > 0 || needLock() == nil {
		pkgs, err = lockedTargets(rest)
		if err != nil {
			return err
		}
	}

	if len(pkgs) == 0 {
		say.Printf(deps.stdout, "No packages in rtly.lock: nothing to update.\n")

		return nil
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	client.Reuse = true

	warm(ctx, client, pkgs)

	return updateAll(ctx, deps, client, pkgs, mode)
}

func updateAll(
	ctx context.Context, deps env, client *fetch.Client, pkgs []lock.Package, mode updateMode,
) error {
	updated := 0

	deps.put(updatedKey, []any{})

	for _, pkg := range pkgs {
		changed, upErr := updateOne(ctx, deps, client, &pkg, mode)
		if upErr != nil {
			return upErr
		}

		if changed {
			updated++
		}
	}

	if updated == 0 {
		say.Printf(deps.stdout, "Up to date: nothing newer to install.\n")
	}

	if mode&previewUpdate != 0 && updated > 0 {
		say.Printf(deps.stdout, "Dry run: nothing was changed.\n")
	}

	return nil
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

			newest, err := client.Resolve(ctx, spec)
			if err == nil && fetch.IsNewer(newest, pkg.Version) {
				_, err = compare(ctx, client, spec, pkg.Version, newest)
			}

			return err
		})
	}

	_ = group.Wait() //nolint:errcheck // the ordered loop meets the same errors
}

func lockedTargets(rest []string) ([]lock.Package, error) {
	file, err := readLock()
	if err != nil {
		return nil, err
	}

	return updateTargets(file, rest)
}

func updateTargets(file lock.File, rest []string) ([]lock.Package, error) {
	if len(rest) == 0 {
		return file.Packages, nil
	}

	pkgs := make([]lock.Package, 0, len(rest))

	for _, text := range rest {
		spec, err := fetch.ParseSpec(text)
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
			return nil, fetch.Fail( //nolint:wrapcheck // worded by fetch
				fetch.ErrRefused,
				spec.Full()+" is not in rtly.lock: run rtly add "+spec.Full(),
			)
		}

		pkgs = append(pkgs, pkg)
	}

	return pkgs, nil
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

	rng, newest, err := updateTarget(ctx, deps, client, spec, pkg, mode)
	if err != nil {
		return false, err
	}

	if !fetch.IsNewer(newest, pkg.Version) {
		return false, nil
	}

	changes, err := compare(ctx, client, spec, pkg.Version, newest)
	if err != nil {
		return false, err
	}

	verb := "Would update"

	apply := mode&previewUpdate == 0
	if apply {
		err = applyVersion(ctx, client, pkg.Name, newest)
		if err != nil {
			return false, err
		}

		verb = "Updated"
	}

	say.Printf(deps.stdout, "%s %s %s to %s\n", verb, pkg.Name, pkg.Version, newest)
	deps.add(updatedKey, map[string]any{
		keyName: pkg.Name, "from": pkg.Version, "to": newest,
		"weaker": diff.Weaker(changes), "applied": apply,
	})

	if apply {
		printNotices(ctx, deps, client, pkg.Name, newest)

		err = followRange(deps, pkg.Name, rng, newest)
		if err != nil {
			return false, err
		}
	}

	warnWeaker(deps, pkg, newest, diff.Weaker(changes))

	return true, nil
}

//nolint:gocritic,revive // nonamedreturns forbids the names it asks for
func updateTarget(
	ctx context.Context, deps env, client *fetch.Client, spec fetch.Spec,
	pkg *lock.Package, mode updateMode,
) (string, string, error) {
	ranges, err := projectRanges()
	if err != nil {
		return "", "", err
	}

	rng := ranges[pkg.Name]

	newest, err := client.Resolve(ctx, spec)
	if err != nil {
		return "", "", err //nolint:wrapcheck // worded by fetch
	}

	if rng != "" && mode&latestUpdate == 0 {
		newest, err = holdBack(ctx, deps, client, spec, rng, pkg.Version, newest)
	}

	return rng, newest, err
}

func warnWeaker(deps env, pkg *lock.Package, newest string, weaker int) {
	if weaker == 0 {
		return
	}

	say.Printf(
		deps.stdout,
		"Warning: %s %s weakens a contract (%s). See them with rtly diff %s %s %s\n",
		pkg.Name, newest, diff.Count(weaker), pkg.Name, pkg.Version, newest,
	)
}

func holdBack(
	ctx context.Context, deps env, client *fetch.Client, spec fetch.Spec,
	rng, current, latest string,
) (string, error) {
	wanted, err := client.ResolveRange(ctx, spec, rng)
	if err != nil {
		return "", err //nolint:wrapcheck // worded by fetch
	}

	if fetch.IsNewer(latest, wanted) && fetch.IsNewer(latest, current) {
		say.Printf(
			deps.stdout, "%s %s is outside the range %s: rtly update --latest %s takes it.\n",
			spec.Full(), latest, rng, spec.Full(),
		)
	}

	return wanted, nil
}

func followRange(deps env, name, rng, version string) error {
	if rng == "" || constraint.Match(rng, version) {
		return nil
	}

	next := "^" + version

	// An exact pin such as =1.2.0 stays exact, as in cargo and uv.
	old, pinned := strings.CutPrefix(constraint.Canonical(rng), "=")
	if pinned && semver.Canonical("v"+old) == "v"+old {
		next = "=" + version
	}

	err := config.SetRange(".", name, next)
	if err != nil {
		return fetch.Fail(fetch.ErrRefused, err.Error()) //nolint:wrapcheck // worded by fetch
	}

	say.Printf(deps.stdout, "rtly.toml now asks for %s@%s\n", name, next)

	return nil
}

func applyVersion(ctx context.Context, client *fetch.Client, name, version string) error {
	all, err := client.AddTree(ctx, ".", name+"@"+version, false)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	return updateBazel(all)
}

func updateBazel(all []fetch.Result) error {
	for i := range all {
		err := bazel.Update(".", all[i].Name, all[i].Version)
		if err != nil {
			return fmt.Errorf("bazel: %w", err)
		}
	}

	return nil
}

func compare(
	ctx context.Context, client *fetch.Client, spec fetch.Spec, before, after string,
) ([]diff.Change, error) {
	spec.Version = before

	old, err := client.Claims(ctx, spec)
	if err != nil {
		return nil, listVersions(ctx, client, spec, err)
	}

	spec.Version = after

	now, err := client.Claims(ctx, spec)
	if err != nil {
		return nil, listVersions(ctx, client, spec, err)
	}

	return diff.Compare(&old, &now), nil
}

// listVersions words a version that is not there the way add and info do.
func listVersions(ctx context.Context, client *fetch.Client, spec fetch.Spec, failed error) error {
	_, err := client.Resolve(ctx, spec)
	if errors.Is(err, fetch.ErrRefused) {
		return err //nolint:wrapcheck // worded by fetch
	}

	return failed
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
