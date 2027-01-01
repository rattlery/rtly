package lsp

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// modules is the tree of the project's sources, each with what it imports when asked.
func (s *Server) modules(ctx context.Context, ask ViewAsk) (Page, error) {
	page := Page{Title: "Modules", Markdown: "", AsOf: "", Took: "", TookAt: 0, Nodes: nil}

	root, ok := s.viewFolder(ask.URI)
	if !ok {
		return page, nil
	}

	if ask.Node == "" {
		page.Nodes = sourceNodes(root)

		return page, nil
	}

	full := filepath.Join(root, filepath.FromSlash(ask.Node))
	if !filepath.IsLocal(filepath.FromSlash(ask.Node)) {
		return page, &Error{Code: codeInvalidParams, Message: "unknown node " + ask.Node}
	}

	now, err := s.project(full).Wait(ctx)
	if err != nil {
		return page, err //nolint:wrapcheck // the request was cancelled
	}

	file := now.File(full)
	if file == nil {
		return page, nil
	}

	doc := newShaped(
		&Document{URI: fileURI(full), Path: full, Text: file.Text, Version: 0}, s.Encoding(),
	)

	for _, use := range file.Uses {
		page.Nodes = append(page.Nodes, Node{
			ID: ask.Node + "#" + use.Path, Label: use.Path, Detail: "", Icon: "references",
			Tip: "", Open: &Location{URI: doc.doc.URI, Range: doc.rangeOf(use.At)},
			Acts: nil, Children: nil, More: false,
		})
	}

	return page, nil
}

// viewFolder is the project of the asked document, or of the first folder of the editor.
func (s *Server) viewFolder(uri string) (string, bool) {
	if dir, ok := s.ProjectDir(uri); ok {
		return dir, true
	}

	s.mu.Lock()
	folders := slices.Clone(s.folders)
	s.mu.Unlock()

	if len(folders) == 0 {
		return "", false
	}

	return s.projectDir(folders[0]), true
}

func sourceNodes(root string) []Node {
	var out []Node

	//nolint:errcheck // what cannot be read is left out
	_ = fs.WalkDir(os.DirFS(root), ".", func(name string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return fs.SkipDir
		case entry.IsDir():
			hidden := name != "." && strings.HasPrefix(entry.Name(), ".")
			if hidden || entry.Name() == "target" || entry.Name() == "node_modules" {
				return fs.SkipDir
			}
		case langOf(name) == LanguageRattle || langOf(name) == LanguageAntt:
			start := Position{Line: 0, Character: 0}
			out = append(out, Node{
				ID: name, Label: name, Detail: "", Icon: "symbol-module", Tip: "",
				Open: &Location{
					URI:   fileURI(filepath.Join(root, filepath.FromSlash(name))),
					Range: Range{Start: start, End: start},
				},
				Acts: nil, Children: nil, More: true,
			})
		default:
		}

		return nil
	})

	return out
}
