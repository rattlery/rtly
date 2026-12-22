package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

func loadGraph() (graph.Graph, error) {
	got, err := graph.Load(".")
	if err != nil {
		return got, fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	return got, nil
}

func treeCmd(_ context.Context, deps env, args []string) error {
	got, err := loadGraph()
	if err != nil {
		return err
	}

	_, asJSON := takeJSON(args)
	if asJSON {
		return printJSON(deps.stdout, treeAsJSON(got))
	}

	if len(got.Nodes) == 0 {
		say.Printf(deps.stdout, "No packages in rtly.lock: %s.\n", noLockHint)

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

	got, err := loadGraph()
	if err != nil {
		return err
	}

	_, found := got.Nodes[spec.Full()]
	if !found {
		return usageError(spec.Full() + " is not in rtly.lock: run rtly tree to see what is")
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

type outdatedRow struct {
	name, current, latest, kind, note string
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

	if len(rest) > 0 {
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

	warmGraph(ctx, client, &got)

	rows, err := collectOutdated(ctx, client, &got)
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

	say.Printf(deps.stdout, "%s", formatOutdated(rows))

	return nil
}

func collectOutdated(
	ctx context.Context, client *fetch.Client, got *graph.Graph,
) ([]outdatedRow, error) {
	var rows []outdatedRow

	for _, name := range sortedNames(*got) {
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
	owner, name, _ := strings.Cut(node.Name, "/")
	spec := fetch.Spec{Owner: owner, Name: name, Version: ""}
	kind := "transitive"

	if got.Direct(node.Name) {
		kind = "direct"
	}

	row := outdatedRow{name: node.Name, current: node.Version, latest: "", kind: kind, note: ""}

	newest, err := client.Resolve(ctx, spec)
	if err != nil {
		return row, false, err //nolint:wrapcheck // worded by fetch
	}

	if !fetch.IsNewer(newest, node.Version) {
		return row, false, nil
	}

	changes, err := compare(ctx, client, spec, node.Version, newest)
	if err != nil {
		return row, false, err
	}

	row.latest = newest

	if weaker := diff.Weaker(changes); weaker > 0 {
		row.note = fmt.Sprintf("weakens a contract (%s)", diff.Count(weaker))
	}

	return row, true, nil
}

func formatOutdated(rows []outdatedRow) string {
	head := outdatedRow{
		name: "Package", current: "Current", latest: "Latest", kind: "Kind", note: "Note",
	}
	all := append([]outdatedRow{head}, rows...)
	widths := [4]int{}

	for _, row := range all {
		for i, cell := range []string{row.name, row.current, row.latest, row.kind} {
			widths[i] = max(widths[i], len(cell))
		}
	}

	lines := make([]string, 0, len(all))

	for _, row := range all {
		line := fmt.Sprintf(
			"%-*s  %-*s  %-*s  %-*s  %s",
			widths[0], row.name, widths[1], row.current,
			widths[2], row.latest, widths[3], row.kind, row.note,
		)
		lines = append(lines, strings.TrimRight(line, " "))
	}

	return strings.Join(lines, "\n") + "\n"
}
