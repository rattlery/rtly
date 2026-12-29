package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/constraint"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/swap"
)

const (
	changesKey = "changes"
	lockPerm   = 0o600
	flagCheck  = "--check"
	flagLocked = "--locked"
	flagFrozen = "--frozen"
)

func inRange(file lock.File, rng string, pkg *lock.Package) bool {
	if rng == "" || constraint.Match(rng, pkg.Version) {
		return true
	}

	return fetch.HighestAsk(".", file, pkg.Name).Version == pkg.Version &&
		constraint.Above(rng, pkg.Version)
}

func serves(file lock.File, ranges map[string]string, dep graph.Dep) bool {
	got, found := file.Find(dep.Name)
	held, pinned := constraint.Pinned(ranges[dep.Name])

	return found && (!fetch.Older(got.Version, dep.Version) || pinned && held == got.Version)
}

func rangeDrift(file lock.File, cfg *config.Config) []string {
	var out []string

	for _, name := range cfg.Dependencies {
		rng := cfg.Ranges[name]

		switch pkg, found := file.Find(name); {
		case !found:
			out = append(out, name+" is in rtly.toml and not in rtly.lock")
		case !inRange(file, rng, &pkg) && !unseen(file, rng, &pkg):
			out = append(out, name+" "+pkg.Version+" is outside the range "+rng+" in rtly.toml")
		default:
		}
	}

	return out
}

func unseen(file lock.File, rng string, pkg *lock.Package) bool {
	return constraint.Above(rng, pkg.Version) && !fetch.AllInstalled(".", file)
}

func sayUnseen(deps env) error {
	file, err := lock.Read(".")
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	ranges, err := projectRanges()
	if err != nil {
		return err
	}

	for _, pkg := range file.Packages {
		rng := ranges[pkg.Name]
		if !inRange(file, rng, &pkg) && unseen(file, rng, &pkg) {
			say.Printf(
				deps.stdout,
				"Warning: %s %s is above the range %s in rtly.toml, so rtly.lock may be out of date. "+
					"Run rtly fetch, then rtly lock --check.\n",
				pkg.Name,
				pkg.Version,
				rng,
			)
		}
	}

	return nil
}

func pinDrift(file lock.File, cfg *config.Config) []string {
	var out []string

	lifted := fetch.BuiltHigher(".", file)
	for i := range lifted {
		item := &lifted[i]

		held, pinned := constraint.Pinned(cfg.Ranges[item.Row.Name])
		if pinned && held == item.Row.Version {
			out = append(out, item.Row.Name+" is pinned to "+held+
				", and MODULE.bazel lacks the single_version_override that keeps it there")
		}
	}

	return out
}

func manifestDrift(file lock.File, cfg *config.Config) []string {
	var out []string

	for _, pkg := range file.Packages {
		if cfg.Dependencies != nil && pkg.Direct != slices.Contains(cfg.Dependencies, pkg.Name) {
			out = append(out, pkg.Name+" is marked direct in one of rtly.toml and rtly.lock only")
		}

		deps, _ := graph.ManifestDeps(".", &pkg)
		for _, dep := range deps {
			if !serves(file, cfg.Ranges, dep) {
				out = append(
					out,
					pkg.Name+" needs "+dep.Name+" "+dep.Version+", which rtly.lock lacks",
				)
			}
		}
	}

	return out
}

// drift lists why rtly.lock does not match rtly.toml and the installed manifests.
func drift() ([]string, error) {
	file, err := lock.Read(".")
	if err != nil {
		return nil, fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	cfg, err := config.Load(".")
	if err != nil {
		return nil, usageError(err.Error())
	}

	out := slices.Concat(rangeDrift(file, &cfg), manifestDrift(file, &cfg), pinDrift(file, &cfg))

	orphans, err := unused(file)
	if err != nil {
		return nil, err
	}

	for _, name := range orphans {
		out = append(out, name+" is in rtly.lock and nothing needs it")
	}

	return out, nil
}

func unused(file lock.File) ([]string, error) {
	got, err := loadGraph()
	if err != nil {
		return nil, err
	}

	cfg, err := config.Load(".")
	if err != nil {
		return nil, usageError(err.Error())
	}

	if cfg.Dependencies != nil {
		got.Roots = cfg.Dependencies
	}

	seen := map[string]bool{}
	queue := slices.Clone(got.Roots)

	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]

		node, found := got.Nodes[name]
		if !found || seen[name] {
			continue
		}

		if !node.Installed {
			return nil, nil
		}

		seen[name] = true

		queue = append(queue, node.Deps...)
	}

	var out []string

	for _, pkg := range file.Packages {
		if !seen[pkg.Name] {
			out = append(out, pkg.Name)
		}
	}

	return out, nil
}

func lockCmd(ctx context.Context, deps env, args []string) error {
	check := slices.Contains(args, flagCheck)
	args = slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == flagCheck })

	if len(args) > 0 {
		entry, _ := docFor(cmdLock)

		return usageError(extraMessage(entry))
	}

	err := needProject()
	if err != nil {
		return err
	}

	if check {
		off, asked := warnOffLog(ctx, deps)

		return checkLock(ctx, deps, off, asked)
	}

	return refreshLock(ctx, deps, nil)
}

func needProject() error {
	_, err := os.Stat(config.FileName)
	if err == nil {
		return nil
	}

	return needLockTo(cmdLock)
}

func checkLock(ctx context.Context, deps env, off int, asked bool) error {
	problems, err := drift()
	if err != nil {
		return err
	}

	deps.put(changesKey, append([]string{}, problems...))
	sayAskedApart(deps)

	if len(problems) == 0 {
		switch {
		case ctx.Err() != nil:
			return fetch.Fail( //nolint:wrapcheck // worded by fetch
				fetch.ErrNetwork,
				"stopped before rtly.lock was checked against the signed log",
			)
		case off > 0:
		case asked:
			say.Printf(deps.stdout, "rtly.lock is up to date.\n")
		default:
			say.Printf(deps.stdout, "rtly.lock is up to date with rtly.toml.\n")
		}

		return sayUnseen(deps)
	}

	return fetch.Fail( //nolint:wrapcheck // worded by fetch
		fetch.ErrRefused,
		"rtly.lock is out of date, run rtly lock:\n  "+strings.Join(problems, "\n  "),
	)
}

func sayAskedApart(deps env) {
	file, err := lock.Read(".")
	if err != nil || !bazel.IsProject(".") {
		return
	}

	for _, row := range askedApart(".", file) {
		asked, way := bazel.Asks(".", row.Name), "run rtly lock"
		if fetch.Older(row.Version, asked) {
			way = fmt.Sprintf(
				"run rtly lock to take %s into rtly.lock. If it cannot, set the line back to "+
					"bazel_dep(name = %q, version = %q)",
				asked, row.ModuleName(), row.Version,
			)
		}

		say.Printf(
			deps.stdout,
			"Warning: MODULE.bazel asks for %s %s and rtly.lock has %s: %s.\n",
			row.Name, asked, row.Version, way,
		)
	}
}

// refreshLock changes only what rtly.toml or a manifest forces, never a version that still fits.
func refreshLock(ctx context.Context, deps env, lost *lock.File) error {
	before, err := lock.Read(".")
	if err != nil {
		return rebuildLock(ctx, deps, err)
	}

	raw, _ := os.ReadFile(lock.Path(".")) //nolint:errcheck // lock.Read just read it

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	client.Reuse = true

	current, offBefore, err := repairOffLog(ctx, deps, client, before)
	if err != nil {
		return err
	}

	_, err = fetchMissing(ctx, deps, client, current)
	if err != nil {
		return err
	}

	work, err := beginChange(ctx, deps, client)
	if err != nil {
		return err
	}

	work.before = before
	had := moduleLines(before)

	wishes, err := work.relockWith(ctx, client, had)
	if err != nil {
		return err
	}

	err = writeFullNames(raw)
	if err != nil {
		return err
	}

	was, same := before, "rtly.lock is up to date."
	if lost != nil {
		was, same = *lost, "Rebuilt rtly.lock with the same versions."
	}

	same = repairedLine(offBefore, same)
	changes := lockChanges(was, work.after)
	deps.put(changesKey, changes)
	fromModule(changes, wishes, was, work.after)
	work.tellReplaced(had, was)
	sayRefreshed(deps, changes, work.lines, raw, same)
	work.warnTaken(ctx, deps, client)

	sayLeftovers(deps)
	sayNewVersions(deps, offBefore, work.after)
	sayUnread(deps.stdout)

	return nil
}

func rebuildLock(ctx context.Context, deps env, broken error) error {
	cfg, err := config.Load(".")
	if err != nil || cfg.Dependencies == nil || !errors.Is(broken, lock.ErrFormat) ||
		errors.Is(broken, swap.ErrUTF16) || errors.Is(broken, lock.ErrNewer) {
		return fetch.LockProblem(broken) //nolint:wrapcheck // worded by fetch
	}

	raw, err := os.ReadFile(lock.Path("."))
	if err == nil {
		err = lock.Replace(".", nil)
	}

	if err != nil {
		return fetch.Fail(fetch.ErrRefused, err.Error()) //nolint:wrapcheck // worded by fetch
	}

	say.Printf(
		deps.stdout,
		"%v. Rebuilding it from rtly.toml, so versions are picked again.\n",
		broken,
	)

	lost := lock.Salvage(raw)

	err = refreshLock(ctx, deps, &lost)
	if err != nil {
		return errors.Join(err, lock.Replace(".", raw))
	}

	return nil
}

func sayRefreshed(deps env, changes, lines []string, before []byte, same string) {
	for _, change := range changes {
		say.Printf(deps.stdout, "%s\n", change)
	}

	if len(changes) == 0 && !hasOldNames(lock.FileName, before) {
		say.Printf(deps.stdout, "%s\n", same)
	}

	for _, line := range lines {
		say.Printf(deps.stdout, "%s", line)
	}
}

func writeFullNames(before []byte) error {
	for _, file := range []struct {
		write func(string) error
		name  string
	}{{config.Rewrite, config.FileName}, {pack.Rename, pack.ManifestFile}} {
		data, err := os.ReadFile(file.name)
		if err != nil || !hasOldNames(file.name, data) {
			continue
		}

		err = file.write(".")
		if err != nil {
			return fetch.Fail(fetch.ErrRefused, err.Error()) //nolint:wrapcheck // worded by fetch
		}
	}

	if !hasOldNames(lock.FileName, before) {
		return nil
	}

	file, err := lock.Read(".")
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	err = lock.Write(".", file)
	if err != nil {
		return fetch.Fail(fetch.ErrRefused, err.Error()) //nolint:wrapcheck // worded by fetch
	}

	return nil
}

func relock(ctx context.Context, client *fetch.Client) error {
	cfg, err := config.Load(".")
	if err != nil {
		return usageError(err.Error())
	}

	notes := client.Notes
	client.Notes = nil

	defer func() { client.Notes = notes }()

	for _, name := range cfg.Dependencies {
		err = relockOne(ctx, client, name, cfg.Ranges)
		if err != nil {
			return err
		}
	}

	return markDirect(cfg.Dependencies)
}

func relockOne(
	ctx context.Context,
	client *fetch.Client,
	name string,
	ranges map[string]string,
) error {
	rng := ranges[name]

	file, err := lock.Read(".")
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	pkg, found := file.Find(name)
	fits := found && inRange(file, rng, &pkg)
	version := pkg.Version

	if fits && complete(file, ranges, &pkg) {
		return nil
	}

	if !fits {
		version, err = newestFor(ctx, client, name, rng)
		if err != nil {
			return err
		}
	}

	all, err := client.AddTree(ctx, ".", name+"@"+version, true)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	return updateBazel(all)
}

func newestFor(ctx context.Context, client *fetch.Client, name, rng string) (string, error) {
	spec, err := fetch.ParseSpec(name)
	if err != nil {
		return "", usageError(err.Error())
	}

	if held, pinned := constraint.Pinned(rng); pinned {
		return held, nil
	}

	var version string

	if rng == "" {
		version, err = client.Resolve(ctx, spec)
	} else {
		version, err = client.ResolveRange(ctx, spec, rng)
	}

	if err != nil {
		return "", err //nolint:wrapcheck // worded by fetch
	}

	return version, nil
}

func complete(file lock.File, ranges map[string]string, pkg *lock.Package) bool {
	seen := map[string]bool{pkg.Name: true}
	queue := []lock.Package{*pkg}

	for len(queue) > 0 {
		row := queue[0]
		queue = queue[1:]

		deps, ok := graph.ManifestDeps(".", &row)
		if !ok {
			return false
		}

		for _, dep := range deps {
			if !serves(file, ranges, dep) {
				return false
			}

			if next, _ := file.Find(dep.Name); !seen[dep.Name] {
				seen[dep.Name] = true

				queue = append(queue, next)
			}
		}
	}

	return true
}

func markDirect(wanted []string) error {
	if wanted == nil {
		return nil
	}

	file, err := lock.Read(".")
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	old := file.Encode()

	for i := range file.Packages {
		file.Packages[i].Direct = slices.Contains(wanted, file.Packages[i].Name)
	}

	if !bytes.Equal(old, file.Encode()) {
		err = lock.Write(".", file)
		if err != nil {
			return fetch.Fail(fetch.ErrRefused, err.Error()) //nolint:wrapcheck // worded by fetch
		}
	}

	_, err = graph.Prune(".")
	if err != nil {
		return fetch.Fail(fetch.ErrRefused, err.Error()) //nolint:wrapcheck // worded by fetch
	}

	return nil
}

func lockChanges(before, after lock.File) []string {
	out := []string{}

	for _, pkg := range after.Packages {
		old, found := before.Find(pkg.Name)

		switch {
		case !found:
			out = append(out, "Added "+pkg.Name+" "+pkg.Version)
		case old.Version != pkg.Version:
			out = append(out, "Moved "+pkg.Name+" "+old.Version+" to "+pkg.Version)
		case old.Direct != pkg.Direct:
			out = append(out, "Marked "+pkg.Name+" as in rtly.toml")
		default:
		}
	}

	for _, pkg := range before.Packages {
		_, found := after.Find(pkg.Name)
		if !found {
			out = append(out, "Removed "+pkg.Name+" "+pkg.Version)
		}
	}

	slices.Sort(out)

	return out
}

// fromModule says where a moved version came from.
func fromModule(changes []string, wishes map[string]string, before, after lock.File) {
	for name, asked := range wishes {
		old, _ := before.Find(name)
		now, _ := after.Find(name)

		at := slices.Index(changes, "Moved "+name+" "+old.Version+" to "+asked)
		if now.Version == asked && at >= 0 {
			changes[at] = name + ": " + old.Version + " -> " + asked + ", from MODULE.bazel"
		}
	}
}

// lockedFetch puts rtly.lock back and fails when installing would have changed it.
func lockedFetch(out io.Writer, run func() error) error {
	err := checkQuietly()
	if err != nil {
		return err
	}

	before, err := os.ReadFile(lock.Path("."))
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	err = run()
	if err != nil {
		return err
	}

	err = restoreLock(before)
	if err != nil {
		return err
	}

	if hasOldNames(lock.FileName, before) {
		say.Printf(out, "%s\n", oldLockLine)
	}

	return checkQuietly()
}

// restoreLock undoes what an install wrote and fails unless only the names differ.
func restoreLock(before []byte) error {
	after, readErr := os.ReadFile(lock.Path("."))
	if readErr == nil && bytes.Equal(before, after) {
		return nil
	}

	err := lock.Replace(".", before)
	if err != nil {
		return fetch.Fail(fetch.ErrRefused, err.Error()) //nolint:wrapcheck // worded by fetch
	}

	if readErr == nil && hasOldNames(lock.FileName, before) && sameButNames(before, after) {
		return nil
	}

	return fetch.Fail( //nolint:wrapcheck // worded by fetch
		fetch.ErrRefused, "installing would change rtly.lock: run rtly lock and commit it",
	)
}

func checkQuietly() error {
	problems, err := drift()
	if err != nil || len(problems) == 0 {
		return err
	}

	return fetch.Fail( //nolint:wrapcheck // worded by fetch
		fetch.ErrRefused,
		"rtly.lock is out of date, run rtly lock:\n  "+strings.Join(problems, "\n  "),
	)
}
