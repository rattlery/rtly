package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

func loadLocked() (graph.Graph, error) {
	err := needLock()
	if err != nil {
		return graph.Graph{}, err
	}

	return loadGraph()
}

// lockedOrNone reads a missing rtly.lock as an empty one, and says so.
func lockedOrNone(deps env) (graph.Graph, error) {
	if saidNoLock(deps) {
		return graph.Graph{Nodes: nil, Roots: nil}, nil
	}

	return loadGraph()
}

func saidNoLock(deps env) bool {
	err := needLock()
	if err != nil {
		deps.errlog.Println("rtly:", err)
	}

	return err != nil
}

func sayNoPackages(deps env) {
	if needLock() == nil {
		say.Printf(deps.stdout, "No packages in rtly.lock: %s.\n", noLockHint)
	}
}

func loadGraph() (graph.Graph, error) {
	got, err := graph.Load(".")
	if errors.Is(err, config.ErrFormat) {
		return got, usageError(errors.Unwrap(err).Error())
	}

	if err != nil {
		return got, fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	return got, nil
}

func treeCmd(_ context.Context, deps env, args []string) error {
	got, err := lockedOrNone(deps)
	if err != nil {
		return err
	}

	extra, asJSON := takeJSON(args)
	if len(extra) > 0 {
		warn(
			deps,
			[]string{"tree shows every package, so " + extra[0] + " was ignored: see rtly why"},
		)
	}

	if asJSON {
		return printJSON(deps.stdout, treeAsJSON(got))
	}

	if len(got.Nodes) == 0 {
		sayNoPackages(deps)

		return nil
	}

	say.Printf(deps.stdout, "%s", got.Tree())

	return nil
}

func whyCmd(_ context.Context, deps env, args []string) error {
	args, asJSON := takeJSON(args)
	if len(args) != 1 {
		entry, _ := docFor(cmdWhy)

		return usageError(missingMessage(entry))
	}

	spec, err := fetch.ParseSpec(args[0])
	if err != nil {
		return usageError(err.Error())
	}

	got, err := loadLocked()
	if err != nil {
		return err
	}

	_, found := got.Nodes[spec.Full()]
	if !found {
		return fetch.Fail( //nolint:wrapcheck // worded by fetch
			fetch.ErrRefused,
			spec.Full()+" is not in rtly.lock: run rtly tree to see what is",
		)
	}

	if asJSON {
		return printJSON(deps.stdout, whyAsJSON(got, spec.Full()))
	}

	if got.Direct(spec.Full()) {
		say.Printf(deps.stdout, "%s is a direct dependency.\n", spec.Full())
	}

	for _, path := range got.Why(spec.Full()) {
		if strings.Contains(path, " -> ") {
			say.Printf(deps.stdout, "%s\n", path)
		}
	}

	return nil
}

func chosenNames(got graph.Graph, asked []string) ([]string, error) {
	if len(asked) == 0 {
		return sortedNames(got), nil
	}

	return lockedName(sortedNames(got), asked[0])
}

// lockedName narrows names to the one package the person asked about.
func lockedName(names []string, text string) ([]string, error) {
	spec, err := fetch.ParseSpec(text)
	if err != nil {
		return nil, usageError(err.Error())
	}

	if !slices.Contains(names, spec.Full()) {
		return nil, fetch.Fail( //nolint:wrapcheck // worded by fetch
			fetch.ErrRefused,
			spec.Full()+" is not in rtly.lock: run rtly tree to see what is",
		)
	}

	return []string{spec.Full()}, nil
}

type outdatedRow struct {
	name, current, wanted, latest, kind, note string
}

func warmGraph(ctx context.Context, client *fetch.Client, got *graph.Graph) {
	locked := make([]lock.Package, 0, len(got.Nodes))
	for _, node := range got.Nodes {
		locked = append(locked, lock.Package{
			Name:      node.Name,
			Version:   node.Version,
			SHA256:    "",
			Publisher: "",
			Index:     0,
			Direct:    false,
		})
	}

	client.Reuse = true

	warm(ctx, client, locked)
}

func outdatedCmd(ctx context.Context, deps env, args []string) error {
	args, asJSON := takeJSON(args)

	rest, err := dropWaitFlags(cmdOutdated, args)
	if err != nil {
		return err
	}

	if len(rest) > 1 {
		entry, _ := docFor(cmdOutdated)

		return usageError(extraMessage(entry))
	}

	err = needLock()
	if err != nil {
		return err
	}

	got, err := loadGraph()
	if err != nil {
		return err
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	names, err := chosenNames(got, rest)
	if err != nil {
		return err
	}

	warmGraph(ctx, client, &got)

	rows, err := collectOutdated(ctx, client, &got, names)
	if err != nil {
		return err
	}

	if asJSON {
		return printJSON(deps.stdout, outdatedAsJSON(rows))
	}

	if len(rows) == 0 {
		say.Printf(deps.stdout, "Up to date: nothing newer to install.\n")

		return nil
	}

	say.Printf(deps.stdout, "%s%s\n", formatOutdated(rows), outdatedHint(rows))

	return nil
}

func outdatedHint(rows []outdatedRow) string {
	if slices.ContainsFunc(rows, func(row outdatedRow) bool { return row.wanted != row.latest }) {
		return "Wanted is the newest version rtly.toml allows. rtly update takes it, " +
			"rtly update --latest takes Latest."
	}

	return "rtly update takes the Latest versions."
}

func collectOutdated(
	ctx context.Context, client *fetch.Client, got *graph.Graph, names []string,
) ([]outdatedRow, error) {
	var rows []outdatedRow

	for _, name := range names {
		row, found, err := outdatedRowFor(ctx, client, got, got.Nodes[name])
		if err != nil {
			return nil, err
		}

		if found {
			rows = append(rows, row)
		}
	}

	return rows, nil
}

func sortedNames(got graph.Graph) []string {
	names := make([]string, 0, len(got.Nodes))
	for name := range got.Nodes {
		names = append(names, name)
	}

	slices.Sort(names)

	return names
}

func outdatedRowFor(
	ctx context.Context, client *fetch.Client, got *graph.Graph, node graph.Node,
) (outdatedRow, bool, error) {
	owner, name := lock.SplitName(node.Name)
	spec := fetch.Spec{Owner: owner, Name: name, Version: ""}
	kind := "transitive"

	if got.Direct(node.Name) {
		kind = "direct"
	}

	row := outdatedRow{
		name:    node.Name,
		current: node.Version,
		wanted:  "",
		latest:  "",
		kind:    kind,
		note:    "",
	}

	newest, err := client.Resolve(ctx, spec)
	if err != nil {
		return row, false, err //nolint:wrapcheck // worded by fetch
	}

	if !fetch.IsNewer(newest, node.Version) {
		return row, false, nil
	}

	changes, err := compare(ctx, client, spec, node.Version, newest)
	unchecked := errors.Is(err, fetch.ErrNetwork)

	if err != nil && !unchecked {
		return row, false, err
	}

	row.latest = newest

	row.wanted, err = wantedVersion(ctx, client, spec, node.Version, newest)
	if err != nil {
		return row, false, err
	}

	if unchecked {
		row.note = "contracts not checked"
	} else if weaker := diff.Weaker(changes); weaker > 0 {
		row.note = fmt.Sprintf("weakens a contract (%s)", diff.Count(weaker))
	}

	return row, true, nil
}

// wantedVersion is the newest version the range in rtly.toml allows.
func wantedVersion(
	ctx context.Context, client *fetch.Client, spec fetch.Spec, current, latest string,
) (string, error) {
	ranges, err := projectRanges()
	if err != nil {
		return "", err
	}

	rng := ranges[spec.Full()]
	if rng == "" {
		return latest, nil
	}

	wanted, err := client.ResolveRange(ctx, spec, rng)
	if errors.Is(err, fetch.ErrRefused) || (err == nil && !fetch.IsNewer(wanted, current)) {
		return current, nil
	}

	return wanted, err //nolint:wrapcheck // worded by fetch
}

func formatOutdated(rows []outdatedRow) string {
	limited := slices.ContainsFunc(rows, func(row outdatedRow) bool {
		return row.wanted != "" && row.wanted != row.latest
	})
	head := outdatedRow{
		name: "Package", current: "Current", wanted: "Wanted", latest: "Latest",
		kind: "Kind", note: "Note",
	}
	table := make([][]string, 0, len(rows)+1)

	for _, row := range append([]outdatedRow{head}, rows...) {
		cells := []string{row.name, row.current}
		if limited {
			cells = append(cells, row.wanted)
		}

		table = append(table, append(cells, row.latest, row.kind, row.note))
	}

	return columns(table)
}
