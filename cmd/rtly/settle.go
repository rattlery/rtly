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
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
)

const mixedLock = "rtly 0.11.0 and older cannot work on this rtly.lock, since it holds another " +
	"version than a package asks for: everyone on this project, and its CI, needs 0.12.0.\n"

type lockWork struct {
	before lock.File
	after  lock.File
	fit    map[string]bool
	low    map[string]bool
	stays  map[string]string
	held   map[string]string
	lines  []string
	noted  []string
	taken  []fetch.Result
	added  []fetch.Result
	whole  bool
	mixed  bool
}

func (w *lockWork) sayf(format string, args ...any) {
	w.lines = append(w.lines, fmt.Sprintf(format, args...))
}

func installLocked(ctx context.Context, deps env, client *fetch.Client) error {
	file, err := lock.Read(".")
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	err = client.InstallLocked(ctx, ".", file)
	if err != nil && (errors.Is(err, fetch.ErrNetwork) || !ofAnOffRow(ctx, deps, file, err)) {
		say.Printf(
			deps.stdout,
			"Warning: not every package in rtly.lock could be installed, so rtly cannot see "+
				"what they all ask for: %s. Run rtly lock later.\n",
			strings.TrimSuffix(err.Error(), "."),
		)
	}

	return nil
}

// ofAnOffRow reports whether err is about a row that the log does not hold, which is named elsewhere.
func ofAnOffRow(ctx context.Context, deps env, file lock.File, err error) bool {
	off, _ := offRows(ctx, deps, file)

	return slices.ContainsFunc(off, func(answer logAnswer) bool {
		return strings.Contains(err.Error(), answer.row.Name+"@")
	})
}

func beginChange(ctx context.Context, deps env, client *fetch.Client) (*lockWork, error) {
	err := installLocked(ctx, deps, client)
	if err != nil {
		return nil, err
	}

	file, err := lock.Read(".")
	if err != nil {
		return nil, fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	cfg, err := config.Load(".")
	if err != nil {
		return nil, usageError(err.Error())
	}

	work := &lockWork{
		before: file,
		after:  file,
		fit:    map[string]bool{},
		low:    map[string]bool{},
		lines:  nil,
		noted:  nil,
		taken:  nil,
		added:  nil,
		stays:  map[string]string{},
		held:   map[string]string{},
		whole:  fetch.AllInstalled(".", file),
		mixed:  fetch.Mixed(".", file),
	}

	for _, name := range cfg.Dependencies {
		work.fit[name] = settled(file, cfg.Ranges, name)
	}

	asks := fetch.HighestAsks(".", file)
	for _, row := range file.Packages {
		work.low[row.Name] = below(&row, asks)
	}

	return work, nil
}

func below(row *lock.Package, asks map[string]fetch.Ask) bool {
	ask, found := asks[row.Name]

	return found && fetch.Older(row.Version, ask.Version)
}

func settled(file lock.File, ranges map[string]string, name string) bool {
	pkg, found := file.Find(name)

	return found && inRange(file, ranges[name], &pkg) && complete(file, ranges, &pkg)
}

func (w *lockWork) finish(ctx context.Context, client *fetch.Client) error {
	err := w.resettle(ctx, client)
	if err != nil {
		return err
	}

	w.after, err = lock.Read(".")
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	if w.whole && !w.mixed && fetch.Mixed(".", w.after) {
		w.sayf(mixedLock)
	}

	err = w.settleBazel()
	if err != nil {
		return err
	}

	w.restateManifest()

	return nil
}

// raiseIndirect brings each older line of an indirect dependency up to the lock.
func (w *lockWork) raiseIndirect() error {
	for _, row := range askedApart(".", w.after) {
		if _, kept := w.held[row.Name]; kept || row.Direct {
			continue
		}

		err := bazel.Update(".", row.Name, row.Version)
		if err != nil {
			return fmt.Errorf("bazel: %w", err)
		}

		w.sayf("MODULE.bazel now asks for %s %s.\n", row.Name, row.Version)
	}

	return nil
}

func (w *lockWork) finishLock(ctx context.Context, client *fetch.Client) error {
	err := w.finish(ctx, client)
	if err != nil || !bazel.IsProject(".") {
		return err
	}

	err = w.raiseIndirect()
	if err != nil {
		return err
	}

	if bazel.Check(".", w.after) == nil {
		return w.keepHeld()
	}

	for _, row := range w.after.Packages {
		if !row.Direct {
			continue
		}

		err = w.askFor(&row)
		if err != nil {
			return fmt.Errorf("bazel: %w", err)
		}
	}

	return w.keepHeld()
}

func askedApart(dir string, file lock.File) []lock.Package {
	var out []lock.Package

	for _, row := range file.Packages {
		asked := bazel.Asks(dir, row.Name)
		if asked != "" && asked != row.Version && !bazel.Overridden(dir, row.Name, row.Version) {
			out = append(out, row)
		}
	}

	return out
}

func (w *lockWork) restateManifest() {
	changed, gone, err := pack.Sync(".")
	if err != nil {
		w.sayf("Warning: rattlery.json was not updated: %s.\n", err)
	}

	for _, dep := range changed {
		if rng := w.stays[dep.Name]; rng != "" {
			w.sayf("rattlery.json now asks for %s %s or newer, so users of your published package "+
				"get that, while this project stays on %s.\n", dep.Name, dep.Version, rng)

			continue
		}

		w.sayf("rattlery.json now asks for %s %s or newer.\n", dep.Name, dep.Version)
	}

	for _, name := range gone {
		w.sayf("rattlery.json no longer lists %s.\n", name)
	}
}

func (w *lockWork) resettle(ctx context.Context, client *fetch.Client) error {
	cfg, err := config.Load(".")
	if err != nil {
		return usageError(err.Error())
	}

	if !w.whole {
		return nil
	}

	notes := client.Notes
	client.Notes = nil

	defer func() { client.Notes = notes }()

	for _, name := range cfg.Dependencies {
		file, readErr := lock.Read(".")
		if readErr != nil {
			return fetch.LockProblem(readErr) //nolint:wrapcheck // worded by fetch
		}

		if !w.fit[name] || settled(file, cfg.Ranges, name) {
			continue
		}

		err = relockOne(ctx, client, name, cfg.Ranges)
		if err != nil {
			w.sayf(
				"Warning: %s no longer fits the other packages: %s. Run rtly lock later.\n",
				name,
				err,
			)
		}
	}

	return nil
}

func (w *lockWork) settleBazel() error {
	if !bazel.IsProject(".") {
		return nil
	}

	for _, old := range w.before.Packages {
		if _, found := w.after.Find(old.Name); found {
			continue
		}

		err := errors.Join(bazel.Remove(".", old.Name), w.unpin(old.Name, old.Version))
		if err != nil {
			return fmt.Errorf("bazel: %w", err)
		}
	}

	asks := fetch.HighestAsks(".", w.after)

	for _, row := range w.after.Packages {
		err := w.settleModule(&row, asks)
		if err != nil {
			return fmt.Errorf("bazel: %w", err)
		}

		w.sayOverridden(&row)
	}

	return nil
}

func (w *lockWork) sayOverridden(row *lock.Package) {
	old, found := w.before.Find(row.Name)
	if !found || old.Version == row.Version {
		return
	}

	for _, override := range bazel.Overrides(".", w.after) {
		if strings.HasSuffix(override, " of "+row.ModuleName()) {
			w.sayf("Warning: MODULE.bazel has a %s, so Bazel may build something else than "+
				"%s from rtly.lock.\n", override, row.Version)
		}
	}
}

func (w *lockWork) settleModule(row *lock.Package, asks map[string]fetch.Ask) error {
	ask, asked := asks[row.Name]

	if below(row, asks) {
		return w.pin(row, ask)
	}

	old, found := w.before.Find(row.Name)
	if found && (w.low[row.Name] || old.Version != row.Version) {
		err := w.unpin(row.Name, old.Version)
		if err != nil {
			return err
		}
	}

	if row.Direct || !asked || ask.Version == row.Version {
		return nil
	}

	return w.askFor(row)
}

func (w *lockWork) pin(row *lock.Package, ask fetch.Ask) error {
	changed, err := bazel.Pin(".", row.Name, row.Version)
	if changed {
		w.sayf(
			"MODULE.bazel now has a single_version_override that keeps %s at %s, since %s.\n",
			row.Name, row.Version, ask,
		)
	}

	return err //nolint:wrapcheck // worded by bazel
}

func (w *lockWork) askFor(row *lock.Package) error {
	if _, kept := w.held[row.Name]; kept || bazel.Asks(".", row.Name) == row.Version {
		return nil
	}

	// Bazel builds the highest version asked for, so the project itself asks for this one.
	err := bazel.Add(".", row.Name, row.Version)
	if err != nil && !errors.Is(err, bazel.ErrLinkedRC) {
		return err //nolint:wrapcheck // worded by bazel
	}

	w.sayf("MODULE.bazel now asks for %s %s.\n", row.Name, row.Version)

	return nil
}

func (w *lockWork) unpin(name, version string) error {
	changed, err := bazel.Unpin(".", name, version)
	if changed {
		w.sayf("MODULE.bazel no longer has the single_version_override of %s.\n", name)
	}

	return err //nolint:wrapcheck // worded by bazel
}

func (w *lockWork) cameIn(
	ctx context.Context, deps env, client *fetch.Client, row *lock.Package, named []string,
) {
	say.Printf(deps.stdout, "%s %s %s\n", would(ctx, "Added"), row.Name, row.Version)
	w.notices(ctx, deps, client, row)

	code := installedCode(row.Name, row.Version)
	if parent := w.moverOf(named); parent != nil {
		if code != nil {
			deps.add("added", map[string]any{
				keyName: row.Name, "to": row.Version, buildKey: code,
			})
		}

		sayNeeded(deps.stdout, parent, row.Name, code)
	} else {
		sayBuild(deps.stdout, row.Name, code)
	}
}

// moverOf is the one package an update named, when it moved.
func (w *lockWork) moverOf(named []string) *lock.Package {
	if len(named) != 1 {
		return nil
	}

	old, had := w.before.Find(named[0])
	row, found := w.after.Find(named[0])

	if !had || !found || old.Version == row.Version {
		return nil
	}

	return &row
}

func (w *lockWork) report(ctx context.Context, deps env, client *fetch.Client, named ...string) {
	for _, row := range w.after.Packages {
		old, found := w.before.Find(row.Name)

		switch {
		case slices.Contains(named, row.Name), found && old.Version == row.Version:
		case !found:
			w.cameIn(ctx, deps, client, &row, named)
		default:
			changes, compared := changesIn(ctx, client, &old, row.Version)
			sayUpdated(ctx, deps, client, &versionMove{
				old: &old, version: row.Version, changes: changes, compared: compared,
				mode: modeOf(ctx), took: nil, asks: "",
			})
			w.notices(ctx, deps, client, &row)
		}
	}

	for _, name := range w.gone() {
		if !slices.Contains(named, name) {
			say.Printf(deps.stdout, "%s %s (nothing needs it now)\n", would(ctx, "Removed"), name)
		}
	}

	for _, line := range w.lines {
		say.Printf(deps.stdout, "%s", wouldChange(ctx, line))
	}

	for _, folder := range client.PruneInstalled(ctx, ".", w.before.Packages, w.after.Packages) {
		say.Printf(
			deps.stdout,
			"Warning: kept %s, since rtly cannot tell that its files are unchanged.\n",
			folder,
		)
	}
}

func (w *lockWork) notices(ctx context.Context, deps env, client *fetch.Client, row *lock.Package) {
	if !slices.Contains(w.noted, row.Name) {
		printNotices(ctx, deps, client, row.Name, row.Version)
	}
}

func (w *lockWork) told(all []fetch.Result) []string {
	var out []string

	for i := range all {
		w.noted = append(w.noted, all[i].Name)

		if _, found := w.before.Find(all[i].Name); !found {
			out = append(out, all[i].Name)
		}
	}

	return out
}

func (w *lockWork) gone() []string {
	var out []string

	for _, old := range w.before.Packages {
		if _, found := w.after.Find(old.Name); !found {
			out = append(out, old.Name)
		}
	}

	return out
}

func changesIn(
	ctx context.Context, client *fetch.Client, old *lock.Package, version string,
) ([]diff.Change, bool) {
	spec, err := fetch.ParseSpec(old.Name)
	if err != nil {
		return nil, false
	}

	changes, err := compare(ctx, client, spec, old.Version, version)
	if err != nil {
		return nil, false
	}

	return changes, diff.Complete(changes)
}

func modeOf(ctx context.Context) updateMode {
	if isDry(ctx) {
		return previewUpdate
	}

	return applyUpdate
}

type versionMove struct {
	old      *lock.Package
	version  string
	asks     string
	changes  []diff.Change
	took     []fetch.Result
	mode     updateMode
	compared bool
}

// versionStatus rates the version a package moved to, from what was just taken where that is known.
func versionStatus(
	ctx context.Context, client *fetch.Client, name, version string, took []fetch.Result,
) string {
	res := fetch.Result{ //nolint:exhaustruct_v5 // the page has the rest
		Name:    name,
		Version: version,
	}

	idx := slices.IndexFunc(took, func(one fetch.Result) bool {
		return one.Name == name && one.Version == version
	})
	if idx >= 0 {
		res = took[idx]
	} else {
		got, err := client.Info(ctx, ".", name+"@"+version)
		if err == nil {
			res = got
		}
	}

	_, got, _ := addedLine(ctx, client, &res)
	status, _ := statusOf(got, shownTrust(res.TrustTier, got))

	return status
}

func sayUpdated(ctx context.Context, deps env, client *fetch.Client, moved *versionMove) {
	old, version, changes := moved.old, moved.version, moved.changes
	apply := moved.mode&previewUpdate == 0
	gateMoved(
		ctx,
		old.Name,
		old.Version,
		version,
		compareResult{changes: changes, compared: moved.compared},
	)
	down := fetch.IsNewer(old.Version, version)

	var verb string

	switch {
	case down && apply:
		verb = "Downgraded"
	case down:
		verb = "Would downgrade"
	case apply:
		verb = "Updated"
	default:
		verb = "Would update"
	}

	tail := ""
	if moved.compared && diff.Weaker(changes) == 0 {
		tail = ", no contract weaker"
	}

	say.Printf(deps.stdout, "%s %s %s to %s: %s%s\n", verb, old.Name, old.Version, version,
		versionStatus(ctx, client, old.Name, version, moved.took), tail)

	if moved.asks != "" {
		say.Printf(deps.stdout, "  rtly.toml: %s\n", moved.asks)
	}

	move := readMove(ctx, client, old, version)
	row := map[string]any{
		keyName:   old.Name,
		"from":    old.Version,
		"to":      version,
		weakerKey: diff.Weaker(changes),
		"applied": apply,
	}
	move.row(row)
	deps.add(updatedKey, row)
	warnWeaker(deps, old, version, changes, &move)
}

func pinOf(rng, version string) string {
	if _, pinned := constraint.Pinned(rng); pinned {
		return "=" + version
	}

	return ""
}
