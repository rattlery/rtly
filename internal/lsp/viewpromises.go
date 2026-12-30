package lsp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/promise"
	"golang.org/x/mod/semver"
)

const promisesTitle = "Promises"

func (p *promises) view(_ context.Context, ask ViewAsk) (Page, error) {
	dir, ok := p.viewDir(ask.URI)
	if !ok {
		return pageOf(promisesTitle, "No package with a rattlery.json is open."), nil
	}

	own := p.read(dir, false) //nolint:contextcheck // only a lens reads in the background
	if own.nowErr != nil {
		return unread(own.nowErr), nil //nolint:nilerr // the page says why
	}

	raw, err := json.Marshal(projectArgs{
		Folder: fileURI(dir), Name: "", Version: "", Bin: false, Example: false,
	})
	if err != nil {
		return Page{}, &Error{Code: codeInternal, Message: err.Error()}
	}

	text, nodes := p.changedRows(&own, raw)

	return pageOf(promisesTitle, text, append(nodes, p.claimRows(&own)...)...), nil
}

func unread(err error) Page { return pageOf(promisesTitle, err.Error()+".") }

// changedRows is every change since the last version, the dropped and reworded ones old beside new.
func (p *promises) changedRows(own *ownPackage, raw json.RawMessage) (string, []Node) {
	if own.last == nil {
		compare := Act{Title: compareTitle, Command: commandCompare, Ask: "", Args: raw}

		return "Not compared with a published version yet.\n",
			[]Node{row("compare", compareTitle, "", compare)}
	}

	changes := own.changes()
	text := []string{advice(own.version, changes)}
	nodes := make([]Node, 0, len(changes))

	for index, change := range changes {
		said := "new"

		if change.Weaker {
			said = "no longer stated"
			if promise.Reworded(&change) {
				said = "changed, " + reworded
			}

			text = append(text, "    "+strings.ReplaceAll(change.Text, "\n", "\n    "))
		}

		node := row("change "+strconv.Itoa(index), change.Name, said)
		node.Open = locate(own, change.Covers, p.server.Encoding())
		nodes = append(nodes, node)
	}

	return strings.Join(text, "\n\n") + "\n", nodes
}

func (p *promises) viewDir(uri string) (string, bool) {
	if at, ok := PathOf(uri); ok {
		if dir, found := p.packageDir(filepath.Dir(at)); found {
			return dir, true
		}
	}

	p.server.mu.Lock()
	folders := slices.Clone(p.server.folders)
	p.server.mu.Unlock()

	for _, folder := range folders {
		if dir, found := p.packageDir(folder); found {
			return dir, true
		}
	}

	return "", false
}

func isEnsures(one ide.Clause) bool { return one.Kind == kindEnsures }

// claimRows says of each public function whether publishing would claim anything about it.
func (p *promises) claimRows(own *ownPackage) []Node {
	claimed := map[string]int{}
	for _, one := range own.now.Claims.Properties {
		claimed[one.Covers]++
	}

	counts, not := row("claims", "Would be claims when published", ""),
		row("unclaimed", "Would not be claims", "")

	for index := range own.now.Functions {
		one := &own.now.Functions[index]
		if !published(&one.Item) {
			continue
		}

		node := row("function "+one.Covers, one.Covers, "")
		node.Open = locate(own, one.Covers, p.server.Encoding())

		switch {
		case claimed[one.Covers] > 0:
			counts.Children = append(counts.Children, node)
		case slices.ContainsFunc(one.Item.Clauses, isEnsures):
			node.Detail = "its file is not reached from the root of the library"
			not.Children = append(not.Children, node)
		default:
			node.Detail = "states no ensures and no total or panics mark"
			not.Children = append(not.Children, node)
		}
	}

	return []Node{counts, not}
}

// locate is where the source has the function now, and nil once it is gone.
func locate(own *ownPackage, covers string, encoding Encoding) *Location {
	for index := range own.now.Functions {
		one := &own.now.Functions[index]
		if one.Covers != covers {
			continue
		}

		doc := Document{URI: "", Path: one.File, Text: one.Text, Version: 0}
		at := Range{
			Start: doc.Position(one.Item.At.Start, encoding),
			End:   doc.Position(one.Item.At.End, encoding),
		}

		return &Location{URI: fileURI(filepath.Join(own.dir, one.File)), Range: at}
	}

	return nil
}

// advice is the next version that the changed promises leave room for, worded as publish does.
func advice(version string, changes []diff.Change) string {
	line := "Since " + version + ": " + diff.Count(len(changes)) + " to what the source states. "

	minor, err := strconv.Atoi(strings.TrimPrefix(
		semver.MajorMinor("v"+version), semver.Major("v"+version)+".",
	))

	switch {
	case diff.Weaker(changes) == 0:
		return line + "Nothing is weaker, so no promise asks for more than a patch version."
	case err != nil:
		return line
	default:
		major := strings.TrimPrefix(semver.Major("v"+version), "v")

		return line + "Promises are dropped or changed: " + major + "." +
			strconv.Itoa(minor+1) + ".0 would fit as the next version."
	}
}
