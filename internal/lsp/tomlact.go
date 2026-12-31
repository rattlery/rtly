package lsp

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/promise"
	"golang.org/x/mod/semver"
)

func prerelease(version string) bool { return semver.Prerelease("v"+version) != "" }

// pre says that the user asked to see pre-releases.
func (t *tomlFeature) pre() bool {
	chosen := t.server.Chosen().Prereleases

	return chosen != nil && *chosen
}

// lenses offer an update on the line of each dependency that has one.
//
//nolint:gocritic // the signature is Feature's
func (t *tomlFeature) lenses(_ context.Context, place Place) []Lens {
	dir, facts := t.asked(place.Doc.Path) //nolint:contextcheck // the read outlives the request
	if facts == nil {
		return nil
	}

	var out []Lens

	uri := fileURI(filepath.Join(dir, config.FileName))
	encoding := t.server.Encoding()

	for _, entry := range dependencies(place.Doc.Text) {
		newer := facts.offers(entry.Name, entry.Range)

		version := newer.inside
		if version == "" {
			version = newer.all
		}

		if version == "" {
			continue
		}

		title := "Update to " + version + ": see what changes"
		if said, known := t.lost.Load(dir + " " + entry.Name + "@" + version); known {
			if words, ok := said.(string); ok {
				title = "Update to " + version + ": " + words
			}
		}

		start := place.Doc.Position(entry.Start, encoding)
		out = append(out, Lens{
			Range: Range{Start: start, End: start},
			Command: &Command{
				Title: title, Command: commandOpenPage,
				Arguments: []any{ViewAsk{
					Position: nil, ID: viewPage, URI: uri,
					Node: pageUpdate + entry.Name + "@" + version,
				}},
			},
		})
	}

	return out
}

// lose says how many calls an update takes a promise from.
func lose(found []promise.Impact) string {
	number := 0

	for _, one := range found {
		if len(one.Lost) > 0 {
			number++
		}
	}

	switch number {
	case 0:
		return "no call loses a promise"
	case 1:
		return "1 call loses a promise"
	default:
		return strconv.Itoa(number) + " calls lose a promise"
	}
}

// changes says what one call loses and newly has to meet.
func changes(one *promise.Impact) string {
	var out []string

	if len(one.Lost) > 0 {
		out = append(out, "loses "+plain(strings.Join(one.Lost, ", ")))
	}

	if len(one.New) > 0 {
		out = append(out, "newly has to meet "+plain(strings.Join(one.New, ", ")))
	}

	return strings.Join(out, ", ")
}

// impacts downloads the newer archive and asks which calls lose a promise by it.
func (t *tomlFeature) impacts(
	ctx context.Context, dir, name, version string,
) ([]promise.Impact, error) {
	client, err := t.connect(dir)
	if err != nil {
		return nil, err
	}

	client.Warnings, client.Notes = io.Discard, io.Discard

	got, err := client.Info(ctx, dir, name+"@"+version)
	if err != nil {
		return nil, err //nolint:wrapcheck // worded by fetch
	}

	data, err := fetch.Download(ctx, client, strings.TrimPrefix(got.SHA256, "sha256:"))
	if err != nil {
		return nil, err //nolint:wrapcheck // worded by fetch
	}

	temp, err := os.MkdirTemp("", "rtly-update-")
	if err != nil {
		return nil, err //nolint:wrapcheck // worded by the system
	}

	defer func() { _ = os.RemoveAll(temp) }() //nolint:errcheck // a temporary folder

	into := filepath.Join(temp, "new")

	err = fetch.Unpack(data, into)
	if err != nil {
		return nil, err //nolint:wrapcheck // worded by fetch
	}

	now, err := t.server.project(filepath.Join(dir, config.FileName)).Wait(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the request was cancelled
	}

	var old string

	if facts := t.known(dir); facts != nil {
		row, _ := facts.file.Find(name)
		old = graph.Folder(dir, name, row.Version)
	}

	return promise.Update( //nolint:wrapcheck // worded by promise
		now, name, os.DirFS(old), os.DirFS(into))
}

func (t *tomlFeature) updatePage(ctx context.Context, dir, name, version string) Page {
	title := plain(name + " " + version)
	named := CommandArgs{ //nolint:exhaustruct_v5 // the rest is for other commands
		Folder:   fileURI(dir),
		Packages: []string{name},
	}

	update := row("update", "Update "+plain(name), "",
		serverAct("Update to the latest version", CommandUpdate, latest(named)))
	if facts := t.known(dir); facts != nil && !facts.breaks(name) {
		update.Acts = append([]Act{serverAct("Update within the range", CommandUpdate, named)},
			update.Acts...)
	}

	found, err := t.impacts(ctx, dir, name, version)
	if err != nil {
		return pageOf(title, "Which calls lose a promise is not known: "+markdown(err.Error()),
			update)
	}

	t.lost.Store(dir+" "+name+"@"+version, lose(found))
	t.server.Refresh("lenses")

	nodes := []Node{update}

	for at := range found {
		node := row("call "+strconv.Itoa(at), plain(found[at].Function), changes(&found[at]))
		node.Open = t.spot(dir, &found[at].Call)
		nodes = append(nodes, node)
	}

	return pageOf(title, lose(found)+".", nodes...)
}

// spot is where a call is, in the unsaved text where the file is open.
func (t *tomlFeature) spot(dir string, call *ide.Ref) *Location {
	path := filepath.FromSlash(call.File)
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}

	inside, err := filepath.Rel(dir, path)
	if err != nil || !filepath.IsLocal(inside) {
		return nil
	}

	text, open := t.server.openSources(dir)[filepath.ToSlash(inside)]
	if !open {
		data, err := os.ReadFile(path) //nolint:gosec // a source of the open project
		if err != nil {
			return nil
		}

		text = string(data)
	}

	if call.At.End > len(text) {
		return nil
	}

	doc := Document{URI: "", Path: path, Text: text, Version: 0}
	encoding := t.server.Encoding()

	return &Location{URI: fileURI(path), Range: Range{
		Start: doc.Position(call.At.Start, encoding), End: doc.Position(call.At.End, encoding),
	}}
}

// sorting reorders the dependencies in the places they have, so nothing else of the file moves.
func (t *tomlFeature) sorting(doc *Document) []tomlAction {
	entries := dependencies(doc.Text)
	written := make([]string, len(entries))

	for at, entry := range entries {
		written[at] = doc.Text[entry.Start:entry.End]
	}

	sorted := slices.Clone(written)
	slices.Sort(sorted)

	var edits []tomlTextEdit

	for at, entry := range entries {
		if sorted[at] != written[at] {
			edits = append(edits, tomlTextEdit{
				NewText: sorted[at], Range: t.span(doc, entry.Start, entry.End),
			})
		}
	}

	if len(edits) == 0 {
		return nil
	}

	return []tomlAction{{
		Edit:    &tomlEdits{Changes: map[string][]tomlTextEdit{doc.URI: edits}},
		Command: nil, Title: "Sort the dependencies", Kind: "source.organizeImports",
	}}
}
