package main

import (
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/graph"
)

const packagesKey = "packages"

func takeJSON(args []string) ([]string, bool) {
	asJSON := slices.Contains(args, flagJSON)

	return slices.DeleteFunc(
		slices.Clone(args),
		func(arg string) bool { return arg == flagJSON },
	), asJSON
}

type outdatedJSON struct {
	Name    string `json:"name"`
	Current string `json:"current"`
	Wanted  string `json:"wanted"`
	Latest  string `json:"latest"`
	Kind    string `json:"kind"`
	Note    string `json:"note"`
	State   string `json:"state,omitempty"`
}

type treeJSON struct {
	Name      string   `json:"name"`
	Version   string   `json:"version"`
	Needs     []string `json:"needs"`
	Direct    bool     `json:"direct"`
	Installed bool     `json:"installed"`
	Dev       bool     `json:"dev,omitempty"`
}

type whyJSON struct {
	Package string     `json:"package"`
	Paths   [][]string `json:"paths"`
	Unread  []string   `json:"unread,omitempty"`
	Direct  bool       `json:"direct"`
}

type changeJSON struct { //nolint:govet // the field order is the order of the keys
	Text   string     `json:"text"`
	Weaker bool       `json:"weaker"`
	Moved  *diff.Move `json:"moved,omitempty"`
}

type diffJSON struct {
	Package string       `json:"package"`
	From    string       `json:"from"`
	To      string       `json:"to"`
	Changes []changeJSON `json:"changes"`
	Weaker  int          `json:"weaker"`
}

func outdatedAsJSON(rows []outdatedRow) map[string][]outdatedJSON {
	out := make([]outdatedJSON, 0, len(rows))

	for _, row := range rows {
		out = append(out, outdatedJSON{
			Name:    row.name,
			Current: row.current,
			Wanted:  row.wanted,
			Latest:  row.latest,
			Kind:    row.kind,
			Note:    row.note,
			State:   row.state,
		})
	}

	return map[string][]outdatedJSON{packagesKey: out}
}

func treeAsJSON(got graph.Graph) map[string][]treeJSON {
	out := make([]treeJSON, 0, len(got.Nodes))

	for _, name := range sortedNames(got) {
		node := got.Nodes[name]
		needs := slices.Clone(node.Deps)

		if needs == nil {
			needs = []string{}
		}

		out = append(out, treeJSON{
			Name: name, Version: node.Version, Direct: got.Direct(name),
			Dev:       got.Direct(name) && got.Dev[name],
			Installed: node.Installed, Needs: needs,
		})
	}

	return map[string][]treeJSON{packagesKey: out}
}

func whyAsJSON(got graph.Graph, name string) whyJSON {
	why := got.Why(name)
	paths := make([][]string, 0, len(why))

	for _, path := range why {
		paths = append(paths, strings.Split(path, " -> "))
	}

	return whyJSON{Package: name, Direct: got.Direct(name), Paths: paths, Unread: notRead(got)}
}

// notRead is the locked packages whose own dependencies are unknown.
func notRead(got graph.Graph) []string {
	var out []string

	for _, one := range sortedNames(got) {
		if !got.Nodes[one].Installed {
			out = append(out, one)
		}
	}

	return out
}

func diffAsJSON(name, before, after string, changes []diff.Change) diffJSON {
	out := diffJSON{
		Package: name, From: before, To: after, Weaker: diff.Weaker(changes),
		Changes: make([]changeJSON, 0, len(changes)),
	}

	for _, change := range changes {
		out.Changes = append(out.Changes, changeJSON{
			Text: change.Text, Weaker: change.Weaker, Moved: change.Moved,
		})
	}

	return out
}
