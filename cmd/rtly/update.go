package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/constraint"
	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
	"golang.org/x/sync/errgroup"
)

const (
	maxFlagArgs  = 2
	diffArgs     = 3
	diffMaxArgs  = diffArgs + 2
	flagCooldown = "--cooldown"
	flagNow      = "--now"
	flagDryRun   = "--dry-run"
	flagLatest   = "--latest"
	updatedKey   = "updated"
	heldKey      = "held_back"
	parallel     = 6
)

type updateMode int

const (
	applyUpdate   updateMode = 0
	previewUpdate updateMode = 1
	latestUpdate  updateMode = 2
	wholeUpdate   updateMode = 4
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

func updateFlags(args []string) updateMode {
	mode := applyUpdate
	if slices.Contains(args, flagDryRun) {
		mode = previewUpdate
	}

	if slices.Contains(args, flagLatest) {
		mode |= latestUpdate
	}

	return mode
}

func updateCmd(ctx context.Context, deps env, args []string) error {
	mode := updateFlags(args)

	args, flagged := takeGateFlag(args)
	args = slices.DeleteFunc(args, func(arg string) bool {
		return arg == flagDryRun || arg == flagLatest
	})

	rest, err := dropWaitFlags(cmdUpdate, args)
	if err != nil {
		return err
	}

	if len(rest) == 0 {
		mode |= wholeUpdate
	}

	if len(rest) == 0 && (saidNoPackages(deps) || saidNoProject(deps)) {
		deps.put(updatedKey, []any{})
		deps.put(heldKey, []any{})

		return nil
	}

	pkgs, err := lockedTargets(rest)
	if err != nil {
		return err
	}

	if len(pkgs) == 0 {
		say.Printf(deps.stdout, "No packages in rtly.lock: nothing to update.\n")
		deps.put(updatedKey, []any{})
		deps.put(heldKey, []any{})

		return nil
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	client.Reuse = true

	warm(ctx, client, pkgs)

	ctx, compilers := checkingCompilers(ctx)
	defer compilers.say(deps)

	return updateGated(ctx, deps, client, pkgs, mode, flagged)
}

func updateGated(
	ctx context.Context, deps env, client *fetch.Client, pkgs []lock.Package,
	mode updateMode, flagged gateFlag,
) error {
	gateBy, err := gateIn(".", flagged)
	if err != nil {
		return err
	}

	held := &gate{by: gateBy, rows: nil}
	if gateBy != "" {
		ctx = context.WithValue(ctx, gateKey{}, held)
	}

	err = updateOrSay(ctx, deps, client, pkgs, mode)
	if err != nil {
		return err
	}

	return updateGate(deps, held, mode)
}

func updateOrSay(
	ctx context.Context, deps env, client *fetch.Client, pkgs []lock.Package, mode updateMode,
) error {
	before := lockBytes()
	locked, lockErr := lock.Read(".")
	had := moduleLines(locked)

	err := updateAll(ctx, deps, client, pkgs, mode)

	if lockErr == nil && mode&previewUpdate == 0 {
		sayReplacedSince(deps, had, locked)
	}

	if errors.Is(err, fetch.ErrNetwork) && bytes.Equal(before, lockBytes()) {
		return fmt.Errorf("could not ask the hub, nothing changed: %w", err)
	}

	return err
}

// lockBytes is empty when the lock cannot be read, which a run that failed to ask leaves as it was.
func lockBytes() []byte {
	data, err := os.ReadFile(lock.FileName)
	if err != nil {
		return nil
	}

	return data
}

func updateAll(
	ctx context.Context, deps env, client *fetch.Client, pkgs []lock.Package, mode updateMode,
) error {
	updated, held, told := 0, 0, new(int)
	ctx = context.WithValue(ctx, toldKey{}, told)

	deps.put(updatedKey, []any{})
	deps.put(heldKey, []any{})

	err := seeAsks(ctx, deps, client, mode)
	if err != nil {
		return err
	}

	for _, target := range pkgs {
		file, err := lock.Read(".")
		if err != nil {
			return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
		}

		pkg, found := file.Find(target.Name)
		if !found {
			continue
		}

		changed, upErr := updateOne(ctx, deps, client, &pkg, mode)
		if upErr != nil {
			return stoppedAt(target.Name, updated, mode, upErr)
		}

		if changed {
			updated++
		}

		if heldBack(ctx, deps, client, &pkg) {
			held++
		}
	}

	sayNothing(deps, updated, held, *told)

	if mode&previewUpdate != 0 && updated > 0 {
		say.Printf(deps.stdout, "Dry run: nothing was changed.\n")
	}

	return nil
}

func stoppedAt(name string, updated int, mode updateMode, err error) error {
	if updated == 0 || mode&previewUpdate != 0 {
		return err
	}

	return fmt.Errorf("stopped at %s after updating %s: %w", name, packageCount(updated), err)
}

// toldKey counts the held packages that already got a line saying so.
type toldKey struct{}

func sayNothing(deps env, updated, held, told int) {
	switch {
	case updated > 0, held > 0 && told >= held:
	case held == 1:
		say.Printf(deps.stdout, "Nothing to install: 1 package stays behind a newer version.\n")
	case held > 1:
		say.Printf(
			deps.stdout,
			"Nothing to install: %d packages stay behind a newer version.\n",
			held,
		)
	case agent.Offline():
		say.Printf(deps.stdout, "Nothing newer in what is saved here.\n")
	default:
		say.Printf(deps.stdout, "Up to date: nothing newer to install.\n")
	}
}

func heldBack(ctx context.Context, deps env, client *fetch.Client, pkg *lock.Package) bool {
	owner, name := lock.SplitName(pkg.Name)

	latest, err := client.Resolve(ctx, fetch.Spec{Owner: owner, Name: name, Version: ""})
	if err != nil || !fetch.IsNewer(latest, pkg.Version) {
		return false
	}

	deps.add(heldKey, map[string]any{keyName: pkg.Name, cmdVersion: pkg.Version, "latest": latest})

	return true
}

func seeAsks(ctx context.Context, deps env, client *fetch.Client, mode updateMode) error {
	if mode&previewUpdate == 0 {
		return installLocked(ctx, deps, client)
	}

	file, err := lock.Read(".")
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	if !fetch.AllInstalled(".", file) {
		say.Printf(
			deps.stdout,
			"Some packages are not installed, so this leaves out what they ask for: "+
				"rtly fetch installs them.\n",
		)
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
			owner, name := lock.SplitName(pkg.Name)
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
		err := lockedName(file, text)
		if err != nil {
			return nil, err
		}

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
	owner, name := lock.SplitName(pkg.Name)
	spec := fetch.Spec{Owner: owner, Name: name, Version: ""}

	rng, newest, err := updateTarget(ctx, deps, client, spec, pkg, mode)
	if err != nil {
		return false, err
	}

	if !fetch.IsNewer(newest, pkg.Version) {
		return false, nil
	}

	version, err := heldUp(deps, pkg, rng, newest)
	if err != nil || version == pkg.Version {
		return false, err
	}

	changes, err := compare(ctx, client, spec, pkg.Version, version)
	if err != nil {
		return false, err
	}

	moved := &versionMove{
		old: pkg, version: version, changes: changes, compared: diff.Complete(changes),
		mode: mode, took: nil, asks: "",
	}

	if mode&previewUpdate != 0 {
		sayUpdated(ctx, deps, client, moved)

		pkg.Version = version

		return true, nil
	}

	work, next, err := applyVersion(ctx, deps, client, pkg.Name, newest, rng)
	if err != nil {
		return false, err
	}

	row, _ := work.after.Find(pkg.Name)
	moved.version, moved.took, moved.asks = row.Version, work.added, next

	sayUpdated(ctx, deps, client, moved)
	printNotices(ctx, deps, client, pkg.Name, row.Version)

	work.report(ctx, deps, client, pkg.Name)

	pkg.Version = row.Version

	return true, nil
}

func heldUp(deps env, pkg *lock.Package, rng, newest string) (string, error) {
	if _, pinned := constraint.Pinned(rng); pinned {
		return newest, nil
	}

	file, err := lock.Read(".")
	if err != nil {
		return "", fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	asker := fetch.HighestAsk(".", file, pkg.Name)
	if asker.Version == "" || !fetch.Older(newest, asker.Version) {
		return newest, nil
	}

	if asker.Version == pkg.Version {
		say.Printf(deps.stdout, "%s stays at %s, since %s.\n", pkg.Name, pkg.Version, asker)
	}

	return asker.Version, nil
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
	if errors.Is(err, fetch.ErrRefused) {
		say.Printf(deps.stdout, "Warning: %s stays at %s: %s.\n", pkg.Name, pkg.Version, err)

		return rng, pkg.Version, nil
	}

	if err != nil {
		return "", "", err //nolint:wrapcheck // worded by fetch
	}

	if rng != "" && mode&latestUpdate == 0 {
		newest, err = holdBack(ctx, deps, client, spec, rng, pkg.Version, newest)
	}

	if err == nil && mode&wholeUpdate != 0 && !pkg.Direct && fetch.IsNewer(newest, pkg.Version) {
		newest, err = leaveToParent(ctx, deps, client, spec, pkg, newest)
	}

	return rng, newest, err
}

func warnWeaker(
	deps env, pkg *lock.Package, newest string, changes []diff.Change, move *buildMove,
) {
	move.say(deps.stdout, pkg, newest, foreignSaid(newest, pkg.Version, changes))

	weaker := diff.Weaker(changes)
	if weaker == 0 {
		return
	}

	say.Printf(
		deps.stdout,
		"Warning: %s %s %s a contract (%s). See them with rtly diff %s %s %s\n",
		pkg.Name,
		newest,
		diff.Verb(changes, false),
		diff.Count(weaker),
		pkg.Name,
		pkg.Version,
		newest,
	)
}

func holdBack(
	ctx context.Context, deps env, client *fetch.Client, spec fetch.Spec,
	rng, current, latest string,
) (string, error) {
	wanted, err := client.ResolveRange(ctx, spec, rng)
	if errors.Is(err, fetch.ErrRefused) {
		sayNoneFits(deps, spec.Full(), rng, current, latest)

		return current, nil
	}

	if err != nil {
		return "", err //nolint:wrapcheck // worded by fetch
	}

	switch {
	case !fetch.IsNewer(latest, wanted) || !fetch.IsNewer(latest, current):
	case wanted == current:
		say.Printf(
			deps.stdout, "%s stays at %s (rtly.toml: %s). To take %s: rtly update --latest %s\n",
			spec.Full(), current, rng, latest, hintName(spec.Full()),
		)

		if told, counting := ctx.Value(toldKey{}).(*int); counting {
			*told++
		}
	default:
		say.Printf(
			deps.stdout, "%s %s is outside the range %s: rtly update --latest %s takes it.\n",
			spec.Full(), latest, rng, hintName(spec.Full()),
		)
	}

	return wanted, nil
}

func sayNoneFits(deps env, name, rng, current, latest string) {
	advice := "."
	if fetch.IsNewer(latest, current) {
		advice = ": rtly update --latest " + hintName(name) + " takes " + latest + "."
	}

	say.Printf(
		deps.stdout,
		"Warning: every version of %s that fits %s is yanked or missing. It stays at %s%s\n",
		name, rng, current, advice,
	)
}

func followRange(name, rng, version string) (string, error) {
	if rng == "" || constraint.Match(rng, version) {
		return "", nil
	}

	next := pinOf(rng, version)
	if next == "" {
		next = "^" + version
	}

	err := config.SetRange(".", name, next)
	if err != nil {
		return "", fetch.Fail(fetch.ErrRefused, err.Error()) //nolint:wrapcheck // worded by fetch
	}

	return next, nil
}

// leaveToParent keeps a package at what its parents ask for, since Bazel builds that version.
func saidNoPackages(deps env) bool {
	said := noPackagesYet(cmdUpdate)
	if said != "" {
		deps.errlog.Println("rtly: " + said + ".")
	}

	return said != ""
}

func leaveToParent(
	ctx context.Context, deps env, client *fetch.Client, spec fetch.Spec,
	pkg *lock.Package, newest string,
) (string, error) {
	file, err := lock.Read(".")
	if err != nil {
		return "", fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	asker := fetch.HighestAsk(".", file, pkg.Name)
	if asker.Version == "" {
		return newest, nil
	}

	cost := ""

	changes, err := compare(ctx, client, spec, pkg.Version, newest)
	if weaker := diff.Weaker(changes); err == nil && weaker > 0 {
		cost = fmt.Sprintf(
			", which %s a contract (%s)",
			diff.Verb(changes, false),
			diff.Count(weaker),
		)
	}

	say.Printf(
		deps.stdout, "%s stays at %s, since %s: rtly update %s takes %s%s.\n",
		pkg.Name, pkg.Version, asker, pkg.Name, newest, cost,
	)

	return pkg.Version, nil
}

func applyVersion(
	ctx context.Context, deps env, client *fetch.Client, name, version, rng string,
) (*lockWork, string, error) {
	work, err := beginChange(ctx, deps, client)
	if err != nil {
		return nil, "", err
	}

	var (
		next string
		took []fetch.Result
	)

	saved := keptFiles(config.FileName, moduleFile)

	client.Asked = map[string]string{name: pinOf(rng, version)}
	// rtly.toml and MODULE.bazel first: lock --check reports a run stopped before rtly.lock.
	client.BeforeLock = func(all []fetch.Result) error {
		var rangeErr error

		took = all

		next, rangeErr = followRange(name, rng, version)
		if rangeErr != nil {
			return rangeErr
		}

		return updateBazel(all)
	}
	_, err = client.AddTree(ctx, ".", name+"@"+version, false)
	client.Asked, client.BeforeLock = nil, nil

	if err != nil {
		return nil, "", errors.Join(err, putBackAll(saved))
	}

	work.added = took
	err = work.finish(ctx, client)

	return work, next, err
}

func updateBazel(all []fetch.Result) error {
	for i := range all {
		if !all[i].Direct && bazel.Overridden(".", all[i].Name, all[i].Version) {
			continue
		}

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

	readFunctions(ctx, client, spec, &old, &now)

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

// diffReport titles the changes by who made the newer version's claims.
func diffReport(
	ctx context.Context, client *fetch.Client, full, before, after string, changes []diff.Change,
) string {
	doc, err := readPackage(ctx, client, full)
	if err != nil || doc.version(after).Via != viaImport {
		return diff.Format(full, before, after, changes)
	}

	return diff.Report(
		fmt.Sprintf("%s %s to %s (read from source by Rattlery)", full, before, after), changes,
	)
}

func diffCmd(ctx context.Context, deps env, args []string) error {
	args, flagged := takeGateFlag(args)

	gateBy, err := gateHere(flagged)
	if err != nil {
		return err
	}

	if slices.Contains(args, flagClaims) {
		return diffClaimsFiles(deps, gateBy, args)
	}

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

	err = checkVersions(base.Full(), args[1:])
	if err != nil {
		return err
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
		out := diffAsJSON(base.Full(), args[1], args[2], changes)

		failed := diffGate(deps, gateBy, base.Full(), args[1], args[2], changes)

		return gatedJSON(deps, failed, out, map[string]any{
			"package": out.Package, "from": out.From, "to": out.To,
			weakerKey: out.Weaker, "changes": out.Changes,
		})
	}

	say.Printf(deps.stdout, "%s",
		diffReport(ctx, client, base.Full(), args[1], args[2], changes))

	return diffGate(deps, gateBy, base.Full(), args[1], args[2], changes)
}

func checkVersions(name string, versions []string) error {
	for _, version := range versions {
		_, err := fetch.ParseSpec(name + "@" + version)
		if err != nil {
			return usageError(err.Error())
		}
	}

	return nil
}
