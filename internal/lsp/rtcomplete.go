package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/pkgdir"
)

const (
	methodProofSymbols = "rattlery/symbols"
	completionKey      = "completionProvider"
	triggerKey         = "triggerCharacters"
)

// The kinds of a completion in the protocol.
const (
	itemMethod    = 2
	itemFunction  = 3
	itemField     = 5
	itemVariable  = 6
	itemInterface = 8
	itemModule    = 9
	itemEnum      = 13
	itemKeyword   = 14
	itemSnippet   = 15
	itemVariant   = 20
	itemConstant  = 21
	itemStruct    = 22
	itemOperator  = 24
)

const (
	snippetFormat = 2
	// A list holds many items, so each carries only the head of its documentation.
	listedLines   = 3
	listedClauses = 8
	listedRunes   = 300
)

func registerTyping(server *Server) {
	triggers := []string{`\`, ".", ":"}

	if given, ok := server.Capabilities[completionKey].(map[string]any); ok {
		if before, listed := given[triggerKey].([]string); listed {
			triggers = slices.Concat(before, triggers)
		}
	}

	server.Capabilities[completionKey] = map[string]any{triggerKey: triggers}

	server.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job: Type, Langs: []string{LanguageRattle, LanguageAntt},
		Complete: server.completeSource, Hover: hoverSymbol,
		Requests: map[string]Handler{
			methodProofSymbols: func(context.Context, json.RawMessage) (any, error) {
				return ide.ProofSymbols(), nil
			},
		},
	})
	server.Listeners = append(server.Listeners, server.nameCrates)
	server.registerSignature()
	server.registerInput()
	server.registerSyntax()
}

// nameCrates lets a trusted folder's sources use a locked package by its crate name.
func (s *Server) nameCrates(method, path string) {
	if method != methodOpen || filepath.Ext(path) != RattleExtension || !s.trustsAt(path) {
		return
	}

	if pkgdir.Strange(s.projectDir(filepath.Dir(path)), "rtly.toml") == "" {
		if project := s.project(path); project.NameCrates() {
			s.readAhead(project)
		}
	}
}

//nolint:gocritic // the signature is Feature's
func (s *Server) completeSource(_ context.Context, here Place) []Completion {
	found := here.Now.Complete(here.File, here.Offset)
	out := make([]Completion, 0, len(found))
	encoding := s.Encoding()
	span := func(from, to int) Range {
		return Range{Start: here.Doc.Position(from, encoding), End: here.Doc.Position(to, encoding)}
	}

	for index := range found {
		one := &found[index]
		if s.ownSnippets && one.Snippet && slices.Contains(repeatedByEditor(), one.Label) {
			continue
		}

		made := Completion{
			TextEdit:   &TextEdit{NewText: one.Insert, Range: span(one.From, here.Offset)},
			Additional: nil, Label: one.Label, Detail: one.Detail,
			SortText: fmt.Sprintf("%05d", index), InsertText: "", Kind: itemKind(one), Format: 0,
			Documentation: listed(one.Item),
		}

		if one.Snippet {
			made.Format = snippetFormat
		}

		if one.Use != nil {
			made.Additional = []TextEdit{
				{NewText: one.Use.Text, Range: span(one.Use.At, one.Use.At)},
			}
		}

		out = append(out, made)
	}

	return out
}

// repeatedByEditor names the snippets that an editor with ownSnippets has itself.
func repeatedByEditor() []string {
	return []string{
		"ensures {}", "fn with contract", "test", "impl Model", "ghost use", "match arms",
		"lemma", "proof by cases", "loop invariants", "spec",
	}
}

// listed is the contract and the first doc lines of what a completion names, or nil.
func listed(item *ide.Item) *markup {
	if item == nil {
		return nil
	}

	lines := strings.SplitN(strings.TrimSpace(item.Doc), "\n", listedLines+1)
	doc := shortened(strings.Join(lines[:min(len(lines), listedLines)], "\n"))

	clauses := slices.Clone(item.Clauses[:min(len(item.Clauses), listedClauses)])
	for index := range clauses {
		clauses[index].Text = shortened(ide.Uncommented(clauses[index].Text))
	}

	text := documented(doc, clauses)
	if text == "" {
		return nil
	}

	return &markup{Kind: markdownKind, Value: text}
}

func shortened(text string) string {
	if runes := []rune(text); len(runes) > listedRunes {
		return string(runes[:listedRunes]) + "…"
	}

	return text
}

func itemKind(one *ide.Word) int {
	switch {
	case one.Keyword:
		return itemKeyword
	case one.Snippet:
		return itemSnippet
	case one.Insert != one.Label && one.Kind == ide.Const:
		return itemOperator
	default:
	}

	kinds := map[ide.Kind]int{
		ide.Func: itemFunction, ide.Struct: itemStruct, ide.Enum: itemEnum,
		ide.Variant: itemVariant, ide.Field: itemField, ide.Trait: itemInterface,
		ide.Module: itemModule, ide.Const: itemConstant, ide.Alias: itemStruct,
		ide.Macro: itemMethod, ide.Spec: itemFunction, ide.Lemma: itemFunction,
		ide.Proof: itemFunction, ide.Param: itemVariable, ide.Local: itemVariable,
	}

	return kinds[one.Kind]
}

// hoverSymbol says how to type the proof symbol under the cursor.
//
//nolint:gocritic // the signature is Feature's
func hoverSymbol(_ context.Context, here Place) string {
	found, _, ok := ide.SymbolAt(here.File.Text, here.Offset)
	if !ok {
		return ""
	}

	return "`" + found.Text + "` " + found.Name + ". Type `" + found.Input + "`, then a space."
}
