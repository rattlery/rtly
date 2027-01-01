package main

import (
	"context"
	"errors"
	"fmt"
	"io"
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
	if saidNoProject(deps) {
		return graph.Graph{Nodes: nil, Dev: nil, Roots: nil}, nil
	}

	return loadGraph()
}

func saidNoProject(deps env) bool {
	where := missingLock()
	if where == "" {
		return false
	}

	what := "no rtly packages in "
	if !strings.HasSuffix(where, noLockHint) {
		what = "no rtly.lock in "
	}

	deps.errlog.Printf("Warning: %s%s.", what, where)

	return true
}

func sayNoPackages(deps env) {
	if missingLock() == "" {
		say.Printf(deps.stdout, "No packages in rtly.lock: %s.\n", noLockHint)
	}
}

// lockedName says why a name without an owner picks no package in rtly.lock.
func lockedName(file lock.File, text string) error {
	word, _, _ := strings.Cut(text, "@")
	if !lock.NameRE.MatchString(word) {
		return nil
	}

	var same, short []string

	for _, row := range file.Packages {
		_, name := lock.SplitName(row.Name)
		short = append(short, name)

		if name == word {
			same = append(same, row.Name)
		}
	}

	switch {
	case len(same) == 1:
		return nil
	case len(same) > 1:
		return usageError(fmt.Sprintf("rtly.lock has several packages called %s: type %s",
			word, strings.Join(same, " or ")))
	}

	hint := "run rtly tree to see what is locked"
	if near := closest(word, short); len(near) > 0 {
		hint = "did you mean " + near[0] + "?"
	}

	message := word + " is not in rtly.lock: " + hint

	return fetch.Fail(fetch.ErrRefused, message) //nolint:wrapcheck // worded by fetch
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

func sayIgnored(deps env, ignored []string) {
	switch {
	case len(ignored) == 0:
	case strings.HasPrefix(ignored[0], "-"):
		deps.errlog.Printf("Warning: unknown flag %s was ignored.", ignored[0])
	default:
		deps.errlog.Printf(
			"Warning: tree shows every package, so %s was ignored: see rtly why.",
			strings.Join(ignored, " "),
		)
	}
}

func treeCmd(_ context.Context, deps env, args []string) error {
	rest, asJSON := takeJSON(args)

	flags, err := readTreeFlags(rest)
	if err != nil {
		return err
	}

	sayIgnored(deps, flags.ignored)

	if missingLock() != "" {
		return needLockTo(cmdTree)
	}

	got, err := loadGraph()
	if err != nil {
		return err
	}

	if flags.noDev {
		got = got.WithoutDev()
	}

	if asJSON {
		return printJSON(deps.stdout, treeAsJSON(got.Within(flags.depth)))
	}

	if len(got.Nodes) == 0 {
		if !flags.noDev {
			sayNoPackages(deps)
		}

		return nil
	}

	if flags.depth == 0 {
		say.Printf(deps.stdout, "--depth 0 shows no packages: direct ones are at --depth 1.\n")

		return nil
	}

	say.Printf(deps.stdout, "%s", withFolders(got.TreeTo(flags.depth), overrideFolders(".")))

	return nil
}

// withFolders puts the override folder beside each line of the tree that has one.
func withFolders(tree string, folders map[string]string) string {
	lines := strings.Split(tree, "\n")

	for at, line := range lines {
		words := strings.Fields(line)
		if len(words) > 0 && folders[words[0]] != "" {
			lines[at] += " (" + folders[words[0]] + ")"
		}
	}

	return strings.Join(lines, "\n")
}

func whyCmd(_ context.Context, deps env, args []string) error {
	args, asJSON := takeJSON(args)
	if len(args) != 1 {
		entry, _ := docFor(cmdWhy)

		return usageError(missingMessage(entry))
	}

	file, err := readLock()
	if err != nil {
		return err
	}

	name, err := onlyName(file, args[0])
	if err != nil {
		return err
	}

	got, err := loadGraph()
	if err != nil {
		return err
	}

	if asJSON {
		return printJSON(deps.stdout, whyAsJSON(got, name))
	}

	sayWhy(deps, got, name)

	return nil
}

func sayWhy(deps env, got graph.Graph, name string) {
	if got.Direct(name) {
		say.Printf(deps.stdout, "%s is a direct dependency.\n", name)
	}

	for _, path := range got.Why(name) {
		if strings.Contains(path, " -> ") {
			say.Printf(deps.stdout, "%s\n", path)
		}
	}

	if unread := notRead(got); len(unread) > 0 {
		warn(
			deps,
			[]string{"a chain may be missing, since what these packages need could not be read: " +
				strings.Join(unread, ", ")},
		)
	}
}

func chosenNames(got graph.Graph, asked []string) ([]string, error) {
	if len(asked) == 0 {
		return sortedNames(got), nil
	}

	file, err := readLock()
	if err != nil {
		return nil, err
	}

	name, err := onlyName(file, asked[0])

	return []string{name}, err
}

// onlyName is the full name of the one locked package that text names.
func onlyName(file lock.File, text string) (string, error) {
	err := lockedName(file, text)
	if err != nil {
		return "", err
	}

	spec, err := fetch.ParseSpec(text)
	if err != nil {
		return "", usageError(err.Error())
	}

	if _, found := file.Find(spec.Full()); !found {
		return "", fetch.Fail( //nolint:wrapcheck // worded by fetch
			fetch.ErrRefused,
			spec.Full()+" is not in rtly.lock: run rtly tree to see what is locked",
		)
	}

	return spec.Full(), nil
}

type outdatedRow struct {
	name, current, wanted, latest, kind, note, state string
	unread                                           bool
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
	client.WarmNotes(ctx, locked)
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

	rows, unread, err := collectOutdated(ctx, client, &got, names)
	if err != nil {
		return err
	}

	if asJSON {
		return printOutdatedJSON(deps, rows, unread)
	}

	sayOutdated(deps, rows, unread)

	return nil
}

func printOutdatedJSON(deps env, rows []outdatedRow, unread []string) error {
	out := map[string]any{packagesKey: outdatedAsJSON(rows)[packagesKey]}

	if len(unread) > 0 {
		out["unread"] = unread

		if deps.errlog != nil {
			deps.errlog.Printf("Warning: %s.", unreadState(len(unread)))
		}
	}

	return printJSON(deps.stdout, out)
}

func sayOutdated(deps env, rows []outdatedRow, unread []string) {
	if len(rows) == 0 && len(unread) > 0 {
		say.Printf(deps.stdout, "Nothing newer to install.\n")
	} else {
		printOutdated(deps.stdout, rows)
	}

	if len(unread) > 0 {
		warn(deps, []string{unreadState(len(unread))})
	}
}

func unreadState(count int) string {
	what := "1 locked version"
	if count > 1 {
		what = fmt.Sprintf("%d locked versions", count)
	}

	return "the package page could not be read, so whether " + what +
		" is deprecated is unknown"
}

func printOutdated(out io.Writer, rows []outdatedRow) {
	if len(rows) == 0 {
		say.Printf(out, "Up to date: nothing newer to install.\n")

		return
	}

	newer := slices.DeleteFunc(slices.Clone(rows), func(row outdatedRow) bool {
		return !fetch.IsNewer(row.latest, row.current)
	})
	say.Printf(out, "%s", formatOutdated(rows))

	if hint := outdatedHint(newer, heldByAsker(newer)); hint != "" {
		say.Printf(out, "%s\n", hint)
	}
}

// heldByAsker names the rows that a plain rtly update leaves, as leaveToParent does.
func heldByAsker(rows []outdatedRow) []string {
	file, err := lock.Read(".")
	if err != nil {
		return nil
	}

	var held []string

	for _, row := range rows {
		pkg, found := file.Find(row.name)
		if found && !pkg.Direct && fetch.HighestAsk(".", file, row.name).Version != "" {
			held = append(held, row.name)
		}
	}

	return held
}

func outdatedHint(rows []outdatedRow, held []string) string {
	kept := ""
	if len(held) > 0 {
		kept = "rtly update keeps " + strings.Join(held, ", ") + " as locked, since other " +
			"packages ask for that: rtly update " + held[0] + " takes its Latest."
	}

	if len(held) == len(rows) {
		return kept
	}

	if slices.ContainsFunc(rows, func(row outdatedRow) bool { return row.wanted != row.latest }) {
		return "Wanted is the newest version rtly.toml allows. rtly update takes it, " +
			"rtly update --latest takes Latest." + after(kept)
	}

	if kept != "" {
		return "rtly update takes the other Latest versions. " + kept
	}

	return "rtly update takes the Latest versions."
}

func after(sentence string) string {
	if sentence == "" {
		return ""
	}

	return " " + sentence
}

func collectOutdated(
	ctx context.Context, client *fetch.Client, got *graph.Graph, names []string,
) ([]outdatedRow, []string, error) {
	var (
		rows   []outdatedRow
		unread []string
	)

	for _, name := range names {
		row, found, err := outdatedRowFor(ctx, client, got, got.Nodes[name])
		if err != nil {
			return nil, nil, err
		}

		if row.unread {
			unread = append(unread, name)
		}

		if found {
			rows = append(rows, row)
		}
	}

	return rows, unread, nil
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
	kind := kindOf(got, node.Name)

	row := outdatedRow{
		name:    node.Name,
		current: node.Version,
		wanted:  "",
		latest:  "",
		kind:    kind,
		note:    "",
		state:   "",
		unread:  false,
	}

	newest, err := client.Resolve(ctx, spec)
	if err != nil {
		return row, false, err //nolint:wrapcheck // worded by fetch
	}

	spec.Version = node.Version

	standing := client.Withdrawn(ctx, spec)

	row.state, row.unread = standing.Said, standing.Unread

	spec.Version = ""

	if !fetch.IsNewer(newest, node.Version) {
		row.wanted, row.latest = node.Version, newest

		return row, row.state != "", nil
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
		row.note = fmt.Sprintf("%s a contract (%s)", diff.Verb(changes, false), diff.Count(weaker))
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
		return fetch.IsNewer(row.latest, row.current) &&
			row.wanted != "" && row.wanted != row.latest
	})
	head := outdatedRow{
		name: "Package", current: "Current", wanted: "Wanted", latest: "Latest",
		kind: "Kind", note: "Note", state: "", unread: false,
	}
	table := make([][]string, 0, len(rows)+1)

	for _, row := range append([]outdatedRow{head}, rows...) {
		cells := []string{row.name, row.current}
		if limited {
			cells = append(cells, row.wanted)
		}

		said := []string{strings.Join(strings.Fields(row.state), " "), row.note}
		said = slices.DeleteFunc(said, func(part string) bool { return part == "" })
		table = append(table, append(cells, row.latest, row.kind, strings.Join(said, "; ")))
	}

	return columns(table)
}
