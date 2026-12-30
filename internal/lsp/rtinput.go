package lsp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/rattlery/rtly/internal/ide"
)

const (
	methodOnType = "textDocument/onTypeFormatting"
	tabWidth     = 4
)

type onType struct {
	Ch      string        `json:"ch"`
	Options formatOptions `json:"options"`
}

type formatOptions struct {
	TabSize      int  `json:"tabSize"`
	InsertSpaces bool `json:"insertSpaces"`
}

func (o formatOptions) unit() string {
	if !o.InsertSpaces && o.TabSize > 0 {
		return "\t"
	}

	if o.TabSize <= 0 {
		return strings.Repeat(" ", tabWidth)
	}

	return strings.Repeat(" ", o.TabSize)
}

func (s *Server) registerInput() {
	s.Capabilities["documentOnTypeFormattingProvider"] = map[string]any{
		"firstTriggerCharacter": "\n", "moreTriggerCharacter": []string{" ", "}"},
	}
	s.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job: Type, Langs: []string{LanguageRattle, LanguageAntt},
		Requests: map[string]Handler{methodOnType: s.onType},
	})
}

func (s *Server) onType(ctx context.Context, raw json.RawMessage) (any, error) {
	var params onType

	err := json.Unmarshal(raw, &params)
	if err != nil {
		return nil, &Error{Code: codeInvalidParams, Message: err.Error()}
	}

	edits := []TextEdit{}

	here, ok := s.typed(ctx, raw)
	if !ok || here.File == nil {
		return edits, nil
	}

	encoding := s.Encoding()
	add := func(from, to int, text string) {
		edits = append(edits, TextEdit{NewText: text, Range: Range{
			Start: here.Doc.Position(from, encoding), End: here.Doc.Position(to, encoding),
		}})
	}

	switch {
	case params.Ch == " ":
		symbolAfterSpace(here.File.Lang, here.Doc.Text[:here.Offset], add)
	case here.File.Lang == ide.Rattle:
		indent(here.Doc.Text, here.Offset, params.Ch, params.Options.unit(), add)
	default:
	}

	return edits, nil
}

// symbolAfterSpace turns a typed name such as \to before the space into its symbol.
func symbolAfterSpace(lang ide.Lang, before string, add func(int, int, string)) {
	text, spaced := strings.CutSuffix(before, " ")
	if !spaced {
		return
	}

	start := strings.LastIndexByte(text, '\\')
	if start < 0 {
		return
	}

	found, ok := ide.SymbolTyped(text[start:])
	if ok && !ide.Quiet(lang, text, len(text)) {
		add(start, len(text), found.Text)
	}
}

func indent(text string, offset int, typed, unit string, add func(int, int, string)) {
	start := strings.LastIndexByte(text[:offset], '\n') + 1
	line, _, _ := strings.Cut(text[start:], "\n")
	now := line[:len(line)-len(strings.TrimLeft(line, " \t"))]

	// A brace that is typed moves only a line that holds nothing else before it.
	if typed == "}" && strings.TrimSpace(text[start:offset]) != "}" {
		return
	}

	want, known := ide.Indentation(text, start, unit)
	if known && want != now {
		add(start, start+len(now), want)
	}

	if typed != "\n" {
		return
	}

	if brace, open := ide.Unclosed(text, start); open {
		next := start + strings.IndexByte(text[start:], '\n') + 1
		add(next, next, brace+"}\n")
	}
}
