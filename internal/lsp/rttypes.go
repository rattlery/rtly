package lsp

import "context"

func registerTypes(server *Server) {
	server.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job: Look, Langs: []string{LanguageRattle}, Hover: hoverType,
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
