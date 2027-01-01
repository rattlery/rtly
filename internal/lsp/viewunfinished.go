package lsp

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/ide"
)

const (
	nodeUnfinished  = "unfinished"
	noUnfinished    = "No unfinished proof is marked in the .antt files."
	nothingRead     = "Nothing was read, since no project or folder is open."
	fetchedPackages = ".rtly/pkgs/"
)

// unfinished lists the proofs of AnTT files that are marked as not written. It only reads text.
func (c *checker) unfinished(ctx context.Context, uri string) Page {
	page := Page{Title: "", Markdown: "", AsOf: "", Took: "", TookAt: 0, Nodes: nil}

	roots := c.projects(uri)
	if len(roots) == 0 {
		page.Title, page.Markdown = "Unfinished proofs", nothingRead

		return page
	}

	listed := map[string]bool{}

	for _, root := range roots {
		source := c.anttSources(ctx, root)

		for _, name := range slices.Sorted(maps.Keys(source)) {
			nodes := c.gaps(ctx, root, name, source[name])
			for index := range nodes {
				if !listed[nodes[index].ID] {
					listed[nodes[index].ID] = true
					page.Nodes = append(page.Nodes, nodes[index])
				}
			}
		}
	}

	page.Title = fmt.Sprintf("Unfinished proofs (%d)", len(page.Nodes))
	if len(page.Nodes) == 0 {
		page.Markdown = noUnfinished
	}

	return page
}

// projects are the folders of the asked document, or else of every folder of the editor.
func (c *checker) projects(uri string) []string {
	if root, known := c.dir(uri); known {
		return []string{root}
	}

	c.server.mu.Lock()
	folders := slices.Clone(c.server.folders)
	c.server.mu.Unlock()

	var out []string

	for _, folder := range folders {
		if root, known := c.dir(fileURI(folder)); known && !slices.Contains(out, root) {
			out = append(out, root)
		}
	}

	return out
}

// anttSources is the text of each .antt file of a project but its fetched packages, the editor's
// where it has the file open.
func (c *checker) anttSources(ctx context.Context, root string) map[string]string {
	antt := func(name string) bool {
		return langOf(name) == LanguageAntt && !strings.Contains("/"+name, "/"+fetchedPackages)
	}
	found := diskFiles(root, antt)

	for _, doc := range c.server.documents(ctx) {
		if name := below(root, doc.Path); antt(name) && filepath.IsLocal(name) {
			found[name] = doc.Text
		}
	}

	return found
}

func (c *checker) gaps(ctx context.Context, root, name, text string) []Node {
	read := ide.Read(name, text)
	file := filepath.Join(root, filepath.FromSlash(name))
	doc := Document{URI: fileURI(file), Path: file, Text: text, Version: 0}

	for _, open := range c.server.documents(ctx) {
		if open.Path == file {
			doc.URI = open.URI
		}
	}

	spans := read.Unfinished()
	out := make([]Node, 0, len(spans))

	for _, span := range spans {
		from := doc.Position(span.Start, c.server.Encoding())
		label := "unfinished"

		if item := read.Enclosing(span.Start); item != nil {
			label = item.Name + " unfinished"
		}

		out = append(out, Node{
			Open: &Location{URI: doc.URI, Range: Range{
				Start: from, End: doc.Position(span.End, c.server.Encoding()),
			}},
			ID: nodeUnfinished + " " + file + " " + strconv.Itoa(span.Start), Label: label,
			Detail: name + ":" + strconv.Itoa(from.Line+1), Icon: iconOpen, Tip: "", Acts: nil,
			Children: nil, More: false,
		})
	}

	return out
}
