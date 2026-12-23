package main

import (
	"bytes"
	"context"
	"os"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/constraint"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

const (
	changesKey = "changes"
	lockPerm   = 0o600
	flagCheck  = "--check"
	flagLocked = "--locked"
	flagFrozen = "--frozen"
)

func rangeDrift(file lock.File, cfg *config.Config) []string {
	var out []string

	for _, name := range cfg.Dependencies {
		rng := cfg.Ranges[name]

		switch pkg, found := file.Find(name); {
		case !found:
			out = append(out, name+" is in rtly.toml and not in rtly.lock")
		case rng != "" && !constraint.Match(rng, pkg.Version):
			out = append(out, name+" "+pkg.Version+" is outside the range "+rng+" in rtly.toml")
		default:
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
			got, found := file.Find(dep.Name)
			if !found || got.Version != dep.Version {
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

	out := append(rangeDrift(file, &cfg), manifestDrift(file, &cfg)...)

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
		return checkLock(deps)
	}

	return refreshLock(ctx, deps)
}

func needProject() error {
	_, err := os.Stat(config.FileName)
	if err == nil {
		return nil
	}

	return needLock()
}

func checkLock(deps env) error {
	problems, err := drift()
	if err != nil {
		return err
	}

	deps.put(changesKey, append([]string{}, problems...))

	if len(problems) == 0 {
		say.Printf(deps.stdout, "rtly.lock is up to date.\n")

		return nil
	}

	return fetch.Fail( //nolint:wrapcheck // worded by fetch
		fetch.ErrRefused,
		"rtly.lock is out of date, run rtly lock:\n  "+strings.Join(problems, "\n  "),
	)
}

// refreshLock changes only what rtly.toml or a manifest forces, never a version that still fits.
func refreshLock(ctx context.Context, deps env) error {
	before, err := lock.Read(".")
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	_, err = fetchMissing(ctx, deps, before)
	if err != nil {
		return err
	}

	err = relock(ctx, deps)
	if err != nil {
		return err
	}

	after, err := lock.Read(".")
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	changes := lockChanges(before, after)
	deps.put(changesKey, changes)

	for _, change := range changes {
		say.Printf(deps.stdout, "%s\n", change)
	}

	if len(changes) == 0 {
		say.Printf(deps.stdout, "rtly.lock is up to date.\n")
	}

	return nil
}

func relock(ctx context.Context, deps env) error {
	cfg, err := config.Load(".")
	if err != nil {
		return usageError(err.Error())
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	client.Notes = nil

	for _, name := range cfg.Dependencies {
		err = relockOne(ctx, client, name, cfg.Ranges[name])
		if err != nil {
			return err
		}
	}

	return markDirect(cfg.Dependencies)
}

func relockOne(ctx context.Context, client *fetch.Client, name, rng string) error {
	file, err := lock.Read(".")
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	pkg, found := file.Find(name)
	fits := found && (rng == "" || constraint.Match(rng, pkg.Version))
	version := pkg.Version

	if fits && complete(file, &pkg) {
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

func complete(file lock.File, pkg *lock.Package) bool {
	deps, ok := graph.ManifestDeps(".", pkg)

	return ok && !slices.ContainsFunc(deps, func(dep graph.Dep) bool {
		got, found := file.Find(dep.Name)

		return !found || got.Version != dep.Version
	})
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

// lockedFetch puts rtly.lock back and fails when installing would have changed it.
func lockedFetch(run func() error) error {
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

	after, err := os.ReadFile(lock.Path("."))
	if err != nil || !bytes.Equal(before, after) {
		err = os.WriteFile(lock.Path("."), before, lockPerm) //nolint:gosec // the project folder
		if err != nil {
			return fetch.Fail(fetch.ErrRefused, err.Error()) //nolint:wrapcheck // worded by fetch
		}

		return fetch.Fail( //nolint:wrapcheck // worded by fetch
			fetch.ErrRefused, "installing would change rtly.lock: run rtly lock and commit it",
		)
	}

	return checkQuietly()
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
