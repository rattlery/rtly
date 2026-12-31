package lsp

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/judge"
)

const (
	// A walk that reaches more says so instead of running on.
	walkLimit = 500
	fnNode    = "fn:"
	ownCode   = "this project"
)

// view lists the functions with and without a contract, and below one what it rests on.
func (c *contracts) view(ctx context.Context, ask ViewAsk) (Page, error) {
	page := Page{Title: "Contracts", Markdown: "", AsOf: "", Nodes: nil}

	root, ok := c.server.viewFolder(ask.URI)
	if !ok {
		page.Markdown = "Open a folder first."

		return page, nil
	}

	now, err := c.server.project(filepath.Join(root, "rtly.toml")).Wait(ctx)
	if err != nil {
		return page, err //nolint:wrapcheck // the request was cancelled
	}

	functions := ownFunctions(now)

	if ask.Node != "" {
		for index := range functions {
			if nodeOf(root, &functions[index]) == ask.Node {
				c.server.walked.Store(true)

				page.Nodes = c.restsOn(ctx, now, &functions[index])
			}
		}

		return page, nil
	}

	page.Nodes = c.listed(now, root, functions)

	return page, nil
}

func ownFunctions(now *ide.Snapshot) []ide.Target {
	functions := slices.DeleteFunc(now.Symbols("", 0), func(one ide.Target) bool {
		return !one.Local || one.Item.Kind != ide.Func || one.Item.Test ||
			filepath.Ext(one.File) != RattleExtension
	})
	slices.SortFunc(functions, func(one, other ide.Target) int {
		return cmp.Or(
			cmp.Compare(one.File, other.File), cmp.Compare(one.Item.At.Start, other.Item.At.Start),
		)
	})

	return functions
}

func (c *contracts) listed(now *ide.Snapshot, root string, functions []ide.Target) []Node {
	var with, without []Node

	for index := range functions {
		one := &functions[index]

		file := now.File(one.File)
		if file == nil {
			continue
		}

		made := c.functionNode(now, root, one)
		if file.States(&one.Item) {
			made.Tip = clean(strings.Join(clauses(file, &one.Item), "\n"))
			with = append(with, made)
		} else {
			without = append(without, made)
		}
	}

	shown := "shown"
	if c.hidden.Load() {
		shown = "hidden"
	}

	return []Node{
		row("conditions", "Conditions beside calls", shown,
			Act{Title: "Show or hide", Command: cmdConditions, Ask: "", Args: nil}),
		group("with", "With a contract", with),
		group("without", "Without a contract", without),
	}
}

func group(id, label string, nodes []Node) Node {
	made := row(id, label, strconv.Itoa(len(nodes)))
	made.Children = nodes

	return made
}

func nodeOf(root string, one *ide.Target) string {
	name, _ := within(root, one.File)

	return fnNode + name + ":" + strconv.Itoa(one.Item.At.Start)
}

func (c *contracts) location(now *ide.Snapshot, one *ide.Target) *Location {
	file := now.File(one.File)
	if file == nil {
		return nil
	}

	doc := Document{URI: fileURI(one.File), Path: one.File, Text: file.Text, Version: 0}
	encoding := c.server.Encoding()

	return &Location{URI: doc.URI, Range: Range{
		Start: doc.Position(one.Item.At.Start, encoding),
		End:   doc.Position(one.Item.At.End, encoding),
	}}
}

func (c *contracts) functionNode(now *ide.Snapshot, root string, one *ide.Target) Node {
	name, _ := within(root, one.File)
	made := row(nodeOf(root, one), one.Item.Name, name)
	made.Icon, made.Open, made.More = "symbol-function", c.location(now, one), true

	return made
}

// resting is what a walk through the calls of one function finds unproved.
type resting struct {
	contracts *contracts
	now       *ide.Snapshot
	seen      map[string]bool
	sources   map[string]string
	nodes     []Node
}

func (r *resting) add(one *ide.Target, why string) {
	who := ownCode
	if !one.Local {
		who = one.Package + " " + one.Version
	}

	id := one.File + ":" + strconv.Itoa(one.Item.At.Start) + ":" + why
	made := row(id, plain(one.Item.Name)+": "+why, plain(who))
	made.Open = r.contracts.location(r.now, one)
	r.nodes = append(r.nodes, made)
	r.sources[one.Package] = who
}

// restsOn walks the calls below a function. Only a call in the project's own code is judged, since
// the proof of a package is known by its call there.
func (c *contracts) restsOn(
	ctx context.Context, now *ide.Snapshot, from *ide.Target,
) []Node {
	walk := &resting{
		contracts: c, now: now, seen: map[string]bool{}, sources: map[string]string{"": ownCode},
		nodes: nil,
	}
	queue := []ide.Target{*from}

	for len(queue) > 0 && len(walk.seen) < walkLimit {
		one := queue[0]
		queue = queue[1:]
		key := one.File + ":" + strconv.Itoa(one.Item.At.Start)

		file := now.File(one.File)
		if walk.seen[key] || file == nil {
			continue
		}

		walk.seen[key] = true
		walk.judge(file, &one)
		queue = append(queue, walk.follow(ctx, file, &one)...)
	}

	walk.axioms()

	if len(queue) > 0 {
		walk.nodes = append(walk.nodes, row("more", "More calls were not followed", ""))
	}

	if len(walk.nodes) == 0 {
		walk.nodes = []Node{row("none", "Nothing unproved was found in the calls read", "")}
	}

	return walk.nodes
}

// follow gives the functions that one calls, and judges its calls out of the project.
func (r *resting) follow(ctx context.Context, file *ide.File, one *ide.Target) []ide.Target {
	var out []ide.Target

	calls := r.now.Calls(*one)
	for index := range calls {
		call := &calls[index]
		if call.To.Item.Kind != ide.Func || call.To.Sure == ide.Unknown {
			continue
		}

		if one.Local && !call.To.Local {
			r.asked(ctx, file, call)
		}

		out = append(out, call.To)
	}

	return out
}

func (r *resting) judge(file *ide.File, one *ide.Target) {
	if !file.States(&one.Item) {
		r.add(one, judge.NoContract)
	}

	if _, unsafe := file.Unsafe(&one.Item); unsafe {
		r.add(one, "unsafe code")
	}

	for _, at := range file.OpenProofs() {
		if at.Start >= one.Item.Whole.Start && at.Start < one.Item.Whole.End {
			r.add(one, "left open")

			break
		}
	}

	r.sources[one.Package] = ownCode
	if !one.Local {
		r.sources[one.Package] = one.Package + " " + one.Version
	}
}

func (r *resting) asked(ctx context.Context, file *ide.File, call *ide.Call) {
	here := Place{
		File: file, Now: r.now, Offset: call.At.Start,
		Doc: Document{
			URI: fileURI(call.From.File), Path: call.From.File, Text: file.Text, Version: 0,
		},
	}

	word := r.contracts.proof(ctx, here, call.At.Start)
	if word == judge.NotProved || strings.HasSuffix(word, inDoubt) {
		r.add(&call.To, word)
	}
}

// axioms lists those of every project and package that the walk reached.
func (r *resting) axioms() {
	symbols := r.now.Symbols("", 0)
	for index := range symbols {
		one := &symbols[index]

		file := r.now.File(one.File)
		if _, reached := r.sources[one.Package]; reached && file != nil && file.Axiom(&one.Item) {
			r.add(one, "axiom, which a proof may use")
		}
	}
}
