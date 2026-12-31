package lsp

import (
	"context"

	"github.com/rattlery/rtly/internal/ide"
)

const quickFix = "quickfix"

func registerFixes(server *Server) {
	names := &navigator{server: server}

	server.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job:     Type,
		Langs:   []string{LanguageRattle},
		Actions: names.fixes,
	})
}

// fresh reads the project from disk again before an edit is made for it: not every editor
// reports the files that changed. Open documents still win.
func (n *navigator) fresh(ctx context.Context, path string) (*ide.Snapshot, error) {
	n.server.project(path).Reload()

	return n.read(ctx, path)
}

// fixes offers a missing use line, or the name that was meant.
//
//nolint:gocritic // the signature Feature asks for
func (n *navigator) fixes(ctx context.Context, place Place, span ide.Span) []Action {
	now, err := n.read(ctx, place.Doc.Path)
	if err != nil {
		return nil
	}

	if len(now.Fixes(place.Doc.Path, span.Start)) == 0 {
		return nil
	}

	now, err = n.fresh(ctx, place.Doc.Path)
	if err != nil {
		return nil
	}

	lines := n.lines(now)

	var out []Action

	for _, fix := range now.Fixes(place.Doc.Path, span.Start) {
		out = append(out, Action{
			Title: fix.Title, Kind: quickFix, Command: nil, Preferred: false,
			Edit: &WorkspaceEdit{Changes: map[string][]TextEdit{
				place.Doc.URI: {{NewText: fix.Text, Range: lines.span(place.Doc.Path, fix.At)}},
			}},
		})
	}

	return out
}
