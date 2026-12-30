package lsp

import "context"

// Colour colours a source as a request for its semantic tokens does, and gives how many there are.
func (s *Server) Colour(path, text string) int {
	doc := newShaped(&Document{URI: "", Path: path, Text: text, Version: 0}, UTF16)

	got, ok := s.semanticTokens(context.Background(), doc, nil).(semanticTokens)
	if !ok {
		return 0
	}

	return len(got.Data) / 5
}
