package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/ide"
)

const (
	nodeMarks = "marks"
	maxPart   = 120
	// commandShowGoals is the editor's own command.
	commandShowGoals = "rattlery.showGoals"
	iconOpen         = "circle-large-outline"
	iconChanged      = "history"
	clock            = "15:04"
)

// placed is a goal where its function is now.
type placed struct {
	goal   *goals.Goal
	name   string
	line   int
	change bool
}

// now places the goals of a run in the sources as they are.
func now(run *checked, source map[string]string) []placed {
	read := map[string]*ide.File{}
	out := make([]placed, 0, len(run.history.Report.Goals))

	for index := range run.history.Report.Goals {
		goal := &run.history.Report.Goals[index]
		one := placed{goal: goal, name: goal.File, line: goal.Line, change: false}

		text, known := source[goal.File]
		if _, had := run.source[goal.File]; had && !known {
			one.change = true
		}

		if known && goal.Mark.Path != "" {
			if read[goal.File] == nil {
				read[goal.File] = ide.Read(goal.File, text)
			}

			line, unchanged := goal.Mark.Find(read[goal.File])
			one.change = !unchanged

			if line > 0 {
				one.line = line
			}
		}

		out = append(out, one)
	}

	return out
}

// lost says which lines changed, where the function at a line was checked before and is open now.
func lost(functions []goals.Function, name string) string {
	for _, one := range functions {
		if one.Name != name || !one.Lost {
			continue
		}

		lines := make([]string, 0, len(one.Since))
		for _, line := range one.Since {
			lines = append(lines, strconv.Itoa(line))
		}

		if len(lines) == 0 {
			return "Checked before, open now."
		}

		return "Checked before, open now. Changed lines: " + strings.Join(lines, ", ") + "."
	}

	return ""
}

func (c *checker) view(ctx context.Context, ask ViewAsk) (Page, error) {
	file, named := PathOf(ask.URI)
	switch ask.Node {
	case nodeMarks:
		return c.marks(ctx, ask.URI, file), nil
	case nodeUnfinished:
		return c.unfinished(ctx, ask.URI), nil
	}

	page := Page{Title: "Goals", Markdown: "", AsOf: "", Took: "", TookAt: 0, Nodes: nil}
	wanted := ""

	if named {
		if why := c.blocked(file); why != "" {
			page.Markdown = why

			return page, nil
		}

		wanted, _ = c.dir(ask.URI)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	var text []string

	for _, root := range slices.Sorted(maps.Keys(c.roots)) {
		if wanted != "" && root != wanted {
			continue
		}

		run := c.roots[root]
		text = append(text, summary(run)...)
		page.Nodes = append(page.Nodes, c.rows(ctx, root, run, ask)...)
	}

	if len(c.roots) == 0 {
		text = []string{"Save a file to check it."}
	}

	page.Title = fmt.Sprintf("Goals (%d)", len(page.Nodes))
	page.Markdown = strings.Join(text, "\n\n")

	return page, nil
}

// summary is the state of the last run, with all it said that has no place in a file.
func summary(run *checked) []string {
	var out []string

	if run.checking {
		out = append(out, "Checking.")
	}

	if run.failed != "" {
		out = append(out, run.failed)
	}

	report := &run.history.Report

	for index := range report.Errors {
		if _, known := run.source[report.Errors[index].File]; !known {
			out = append(out, report.Errors[index].Text)
		}
	}

	switch {
	case report.At.IsZero():
	case !report.Complete && len(report.Goals) == 0 && len(report.Errors) == 0:
		out = append(out, "The check failed:\n\n```\n"+report.Raw+"\n```")
	default:
		out = append(out, lastChecked(report.At, run.took))
	}

	return out
}

func lastChecked(at time.Time, took time.Duration) string {
	out := "Last checked " + at.Format(clock)
	if took > 0 {
		out += ", took " + lasted(took)
	}

	return out + "."
}

// lasted says how long something ran, as short as a status bar needs it.
func lasted(took time.Duration) string {
	if took < 10*time.Second {
		return fmt.Sprintf("%.1f s", took.Seconds())
	}

	whole := took.Round(time.Second)
	if whole < time.Minute {
		return fmt.Sprintf("%d s", whole/time.Second)
	}

	return fmt.Sprintf("%d min %d s", whole/time.Minute, whole%time.Minute/time.Second)
}

func (c *checker) rows(ctx context.Context, root string, run *checked, ask ViewAsk) []Node {
	source := c.sources(ctx, root)
	found := now(run, source)
	here := ""

	if file, named := PathOf(ask.URI); named && ask.Position != nil {
		name := below(root, file)
		if text, known := source[name]; known {
			doc := Document{URI: ask.URI, Path: file, Text: text, Version: 0}
			offset := doc.Offset(*ask.Position, c.server.Encoding())

			if item := ide.Read(name, text).Enclosing(offset); item != nil {
				here = name + " " + item.Path
			}
		}
	}

	// The function at the cursor comes first.
	slices.SortStableFunc(found, func(one, two placed) int {
		first := one.name+" "+one.goal.Mark.Path == here
		if first == (two.name+" "+two.goal.Mark.Path == here) {
			return 0
		}

		if first {
			return -1
		}

		return 1
	})

	stale := run.stale(source, diskBuild(root))
	out := make([]Node, 0, len(found))

	for index, one := range found {
		var before []goals.Function
		if text, known := source[one.name]; known {
			before = run.history.Functions(ide.Read(one.name, text), true, stale)
		}

		note := lost(before, one.goal.Function)
		out = append(out, c.row(ctx, root, index, one, source[one.name], note))
	}

	return out
}

// counterexample is the values that break a goal, or empty.
func counterexample(goal *goals.Goal) string {
	values := make([]string, 0, len(goal.Example))
	for _, value := range goal.Example {
		values = append(values, value.Name+" = "+value.Text)
	}

	return strings.Join(values, ", ")
}

// breaking says which values break a goal.
func breaking(goal *goals.Goal) string {
	if values := counterexample(goal); values != "" {
		return "breaks with " + values
	}

	return ""
}

// entry is one line for a goal: its function, its state, the promise and what breaks it.
func entry(goal *goals.Goal) string {
	state := "open"
	if len(goal.Example) > 0 {
		state = "fails"
	}

	promise := goal.Statement
	if inner, found := strings.CutPrefix(promise, "⟦"); found {
		if end := strings.LastIndex(inner, "⟧"); end > 0 {
			promise = inner[:end]
		}
	}

	if promise != "" && strings.HasPrefix(goal.Name, "need-requires-") {
		promise = "a call needs " + promise
	}

	out := strings.TrimSpace(goal.Function + " " + state)
	if promise != "" {
		out += ": " + clipped(promise)
	}

	if values := counterexample(goal); values != "" {
		out += " (" + clipped(values) + ")"
	}

	return plain(out)
}

// clipped bounds a part of an entry, which the compiler makes as long as it likes.
func clipped(text string) string {
	if runes := []rune(text); len(runes) > maxPart {
		return string(runes[:maxPart]) + "…"
	}

	return text
}

// lenses says above each function how many of its promises the last check left open.
//
//nolint:gocritic // the signature is Feature's
func (c *checker) lenses(_ context.Context, place Place) []Lens {
	root, known := c.dir(place.Doc.URI)
	if !known || place.File == nil {
		return nil
	}

	name := below(root, filepath.Clean(place.Doc.Path))

	c.mu.Lock()
	defer c.mu.Unlock()

	run := c.roots[root]
	if run == nil {
		return nil
	}

	found := now(run, map[string]string{name: place.Doc.Text})

	var out []Lens

	for index := range place.File.Items {
		item := &place.File.Items[index]

		var here []placed

		for _, one := range found {
			if one.name == name && one.goal.Mark.Path == item.Path && item.Kind == ide.Func {
				here = append(here, one)
			}
		}

		if len(here) == 0 {
			continue
		}

		title := lensTitle(here)
		at := place.Doc.Position(item.At.Start, c.server.Encoding())
		out = append(out, Lens{
			Range:   Range{Start: at, End: at},
			Command: &Command{Title: title, Command: commandShowGoals, Arguments: nil},
		})
	}

	return out
}

//nolint:gocritic // a Place is passed as the features get it
func (c *checker) judged(ctx context.Context, place Place) map[string]bool {
	root, known := c.dir(place.Doc.URI)
	if !known || place.File == nil {
		return nil
	}

	c.mu.Lock()
	run := c.roots[root]
	c.mu.Unlock()

	if run == nil {
		return nil
	}

	name := below(root, filepath.Clean(place.Doc.Path))
	source, build := c.sources(ctx, root), diskBuild(root)

	c.mu.Lock()
	defer c.mu.Unlock()

	holds := covered(root, &run.history.Report)(name)
	out := map[string]bool{}

	for _, one := range run.history.Functions(place.File, holds, run.stale(source, build)) {
		if one.State != goals.NotRun && one.State != goals.Changed {
			out[one.Path] = true
		}
	}

	return out
}

// lensTitle sums up the goals left in one function.
func lensTitle(here []placed) string {
	fails, changed := false, false

	for _, one := range here {
		fails = fails || len(one.goal.Example) > 0
		changed = changed || one.change
	}

	title := fmt.Sprintf("%d open goals", len(here))

	if len(here) == 1 {
		title = "1 open goal"
	}

	if fails {
		title = "fails"
	}

	if changed {
		title += ", changed since the check"
	}

	return title
}

func (c *checker) row(
	ctx context.Context, root string, index int, one placed, text, note string,
) Node {
	node := Node{
		Open: nil, ID: root + " " + strconv.Itoa(index), Label: entry(one.goal),
		Detail: "", Icon: iconOpen, Tip: "", Acts: nil,
		Children: nil, More: false,
	}

	values := breaking(one.goal)

	switch {
	case one.change:
		node.Detail, node.Icon = "changed since the check", iconChanged
	case values != "":
		node.Icon = "error"
	default:
	}

	if text != "" {
		uri, span := c.spot(ctx, root, one.name, text, one.line)
		node.Open = &Location{URI: uri, Range: span}
	}

	whole := strings.Join(append(slices.Clone(one.goal.Facts), "⊢ "+one.goal.Statement), "\n")
	node.Tip = strings.TrimSpace(strings.Join([]string{note, whole, values}, "\n"))

	//nolint:errcheck,errchkjson // a string always encodes
	args, _ := json.Marshal(whole)
	node.Acts = []Act{
		{Title: "Copy", Command: commandCopyGoal, Ask: "", Args: args},
		{Title: "Pin", Command: "rattlery.pinGoals", Ask: "", Args: nil},
	}

	return node
}

func markTip(one goals.Function, unknown bool) string {
	switch {
	case one.State == goals.Changed:
		return "Checked before the latest change."
	case one.State == goals.NotRun && unknown:
		return "Not known while another promise fails."
	default:
		return lost([]goals.Function{one}, one.Name)
	}
}

// marks gives one node for each function of a file.
func (c *checker) marks(ctx context.Context, uri, file string) Page {
	page := Page{Title: "Marks", Markdown: "", AsOf: "", Took: "", TookAt: 0, Nodes: nil}
	root, known := c.dir(uri)

	if !known || c.blocked(file) != "" {
		return page
	}

	// Read before the lock, which a running check needs too.
	name := below(root, filepath.Clean(file))
	source, build := c.sources(ctx, root), diskBuild(root)

	c.mu.Lock()
	defer c.mu.Unlock()

	run := c.roots[root]
	if run == nil {
		return page
	}

	text, found := source[name]
	if !found {
		return page
	}

	icons := map[goals.State]string{
		goals.Checked: "pass", goals.Open: iconOpen, goals.Failed: "error",
		goals.Changed: iconChanged,
	}
	holds := covered(root, &run.history.Report)(name)

	if run.took > 0 {
		page.Took, page.TookAt = lasted(run.took), run.tookAtMs
	}

	stale := run.stale(source, build)
	report := &run.history.Report
	// The compiler names only what failed, so it says nothing about the rest of such a run.
	unknown := holds && !report.Complete && len(report.Goals) > 0

	for _, one := range run.history.Functions(ide.Read(name, text), holds, stale) {
		where, span := c.spot(ctx, root, name, text, one.Line)
		tip := markTip(one, unknown)

		page.Nodes = append(page.Nodes, Node{
			Open: &Location{URI: where, Range: span}, ID: one.Path, Label: one.Name,
			Detail: "", Icon: icons[one.State], Tip: tip, Acts: nil, Children: nil, More: false,
		})
	}

	return page
}
