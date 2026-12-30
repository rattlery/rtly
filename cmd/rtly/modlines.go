package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

// moduleLines is what MODULE.bazel states for each locked package that has a bazel_dep there.
func moduleLines(file lock.File) map[string]string {
	out := map[string]string{}

	for _, row := range file.Packages {
		if version, found := bazel.DepVersion(".", row.Name); found {
			out[row.Name] = version
		}
	}

	return out
}

// newerLines are the lines that ask for more than rtly.lock holds, which is what the user wants.
func newerLines(lines map[string]string, file lock.File) map[string]string {
	out := map[string]string{}

	for _, row := range file.Packages {
		asked := lines[row.Name]
		if asked != "" && fetch.Older(row.Version, asked) &&
			!bazel.Overridden(".", row.Name, row.Version) {
			out[row.Name] = asked
		}
	}

	return out
}

// relockWith rebuilds rtly.lock, then takes the newer lines into it, or leaves the project as it was.
func (w *lockWork) relockWith(
	ctx context.Context, client *fetch.Client, had map[string]string,
) (map[string]string, error) {
	wishes := newerLines(had, w.before)

	err := orAsBefore(func() error {
		err := relock(ctx, client)
		if err != nil {
			return err
		}

		err = w.takeLines(ctx, client, wishes)
		if err != nil {
			return err
		}

		return w.finishLock(ctx, client)
	})

	return wishes, err
}

// tellReplaced names both versions of each line that changed, in place of the new one alone.
func (w *lockWork) tellReplaced(had map[string]string, was lock.File) {
	replaced := replacedLines(had, was, w.after)

	for name, line := range replaced {
		row, _ := w.after.Find(name)
		asks := fmt.Sprintf("MODULE.bazel now asks for %s %s.\n", name, row.Version)
		w.lines = slices.DeleteFunc(w.lines, func(said string) bool { return said == asks })
		w.lines = append(w.lines, line)
	}

	slices.Sort(w.lines[len(w.lines)-len(replaced):])
}

// takeLines locks what newer lines ask for. A line whose version cannot be had stays and is named.
func (w *lockWork) takeLines(
	ctx context.Context, client *fetch.Client, wishes map[string]string,
) error {
	cfg, err := config.Load(".")
	if err != nil {
		return usageError(err.Error())
	}

	for _, name := range slices.Sorted(maps.Keys(wishes)) {
		file, err := lock.Read(".")
		if err != nil {
			return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
		}

		row, found := file.Find(name)
		asked := wishes[name]

		if !found || !fetch.Older(row.Version, asked) {
			continue
		}

		all, err := takeLine(ctx, client, file, &row, asked, cfg.Ranges[name])
		if err != nil {
			if ctx.Err() != nil || !leavesLine(err) {
				return err
			}

			w.held[name] = asked
			w.sayf(
				"Warning: MODULE.bazel asks for %s %s and rtly.lock has %s, and %s was not taken: %s. "+
					"The line stays. To go back, set it to %q and run rtly lock.\n",
				name,
				asked,
				row.Version,
				asked,
				strings.TrimSuffix(err.Error(), "."),
				row.Version,
			)

			continue
		}

		w.taken = append(w.taken, all...)
	}

	if len(w.taken) == 0 {
		return nil
	}

	return markDirect(cfg.Dependencies)
}

func leavesLine(err error) bool {
	away := errors.Is(err, fetch.ErrNetwork) && !errors.Is(err, fetch.ErrUnwitnessed)

	return away || fetch.NotOnHub(err) || errors.Is(err, errOutsideRange)
}

// warnTaken says of each version a line brought in what add and update say.
func (w *lockWork) warnTaken(ctx context.Context, deps env, client *fetch.Client) {
	said := map[string]bool{}

	for i := range w.taken {
		res := &w.taken[i]
		row, found := w.after.Find(res.Name)
		old, had := w.before.Find(res.Name)

		if said[res.Name] || !found || row.Version != res.Version ||
			had && old.Version == res.Version {
			continue
		}

		said[res.Name] = true

		if had {
			changes, compared := changesIn(ctx, client, &old, row.Version)
			gateMoved(
				ctx,
				old.Name,
				old.Version,
				row.Version,
				compareResult{changes: changes, compared: compared},
			)
			move := readMove(ctx, client, &old, row.Version)
			warnWeaker(deps, &old, row.Version, changes, &move)
		}

		_, got, _ := addedLine(ctx, client, res)
		warnAdded(ctx, deps, client, res, got)

		if !had {
			sayBuild(deps.stdout, res.Name, installedCode(res.Name, res.Version))
		}
	}
}

func takeLine(
	ctx context.Context, client *fetch.Client, file lock.File, row *lock.Package,
	asked, rng string,
) ([]fetch.Result, error) {
	wanted := *row
	wanted.Version = asked

	if row.Direct && !inRange(file, rng, &wanted) {
		return nil, fmt.Errorf("%w %s in rtly.toml", errOutsideRange, rng)
	}

	all, err := client.AddTree(ctx, ".", row.Name+"@"+asked, row.Direct)
	if err != nil {
		return nil, err //nolint:wrapcheck // worded by fetch
	}

	err = updateBazel(all)
	if err != nil {
		return nil, err
	}

	err = bazel.Update(".", row.Name, asked)
	if err != nil {
		return nil, fmt.Errorf("bazel: %w", err)
	}

	return all, nil
}

var errOutsideRange = errors.New("it is outside the range")

// keepHeld writes back a line that was not taken and that another step has moved.
func (w *lockWork) keepHeld() error {
	for _, name := range slices.Sorted(maps.Keys(w.held)) {
		if version, found := bazel.DepVersion(".", name); found && version != w.held[name] {
			err := bazel.Update(".", name, w.held[name])
			if err != nil {
				return fmt.Errorf("bazel: %w", err)
			}
		}
	}

	return nil
}

// replacedLines names each line that changed in a way no move of its package explains.
func replacedLines(had map[string]string, before, after lock.File) map[string]string {
	out := map[string]string{}

	for _, name := range slices.Sorted(maps.Keys(had)) {
		now, found := bazel.DepVersion(".", name)
		old, _ := before.Find(name)
		row, _ := after.Find(name)
		was := had[name]

		if !found || now == was || was == old.Version && now == row.Version {
			continue
		}

		if was == "" {
			out[name] = fmt.Sprintf(
				"MODULE.bazel had no version for %s and now asks for %s.\n",
				name,
				now,
			)

			continue
		}

		out[name] = fmt.Sprintf(
			"MODULE.bazel asked for %s %s and now asks for %s.\n",
			name,
			was,
			now,
		)
	}

	return out
}

func sayReplacedSince(deps env, had map[string]string, before lock.File) {
	after, err := lock.Read(".")
	if err != nil {
		return
	}

	lines := replacedLines(had, before, after)
	for _, name := range slices.Sorted(maps.Keys(lines)) {
		say.Printf(deps.stdout, "%s", lines[name])
	}
}
