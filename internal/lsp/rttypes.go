package lsp

import (
	"context"

	"github.com/rattlery/rtly/internal/ide"
)

func registerTypes(server *Server) {
	types := &typeHints{server: server}

	server.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job: Look, Langs: []string{LanguageRattle}, Hover: hoverType, Hints: types.hints,
	})
}

func hoverType(_ context.Context, asked Place) string { //nolint:gocritic // Feature.Hover
	if asked.Now == nil {
		return ""
	}

	found, ok := asked.Now.TypeAt(asked.Doc.Path, asked.Offset)
	if !ok {
		return ""
	}

	text := found.Type
	if found.Name != "" {
		text = found.Name + ": " + text
	}

	return "```rattle\n" + text + "\n```"
}

type typeHints struct{ server *Server }

// hints writes behind each name of a let the type that the let leaves out.
//
//nolint:gocritic // Feature.Hints
func (t *typeHints) hints(_ context.Context, asked Place, shown ide.Span) []Hint {
	if asked.Now == nil || !t.server.hintsWanted() {
		return nil
	}

	found := asked.Now.LetTypes(asked.Doc.Path, shown)
	if len(found) == 0 {
		return nil
	}

	doc := newShaped(&asked.Doc, t.server.Encoding())
	out := make([]Hint, len(found))

	for index, one := range found {
		out[index] = Hint{
			Label: ": " + one.Type, Tooltip: "", Position: doc.position(one.At.End),
			PaddingLeft: false, PaddingRight: false,
		}
	}

	return out
}
