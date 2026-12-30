package lsp

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/judge"
)

const (
	wordStated    = "stated"
	cmdConditions = "rattlery.server.conditions"
	viewContracts = "contracts"
	labelRunes    = 80
	indentStep    = "    "
)

// contracts shows what functions state.
type contracts struct {
	server *Server
	// judged is the hover on package calls, which alone knows what is proved of them.
	judged Handler
	// hidden turns off the conditions shown beside calls.
	hidden atomic.Bool
}

func registerContracts(s *Server) {
	c := &contracts{server: s, judged: s.Requests[methodHover], hidden: atomic.Bool{}}
	s.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job: Look, Langs: []string{LanguageRattle}, Hover: c.hover, Hints: c.hints,
	})
	s.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job: Type, Langs: []string{LanguageRattle}, Actions: c.actions,
	})
	s.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job:      Packages,
		Commands: map[string]Handler{cmdConditions: c.toggle},
		Views: map[string]func(context.Context, ViewAsk) (Page, error){
			viewContracts: c.view,
		},
	})
	registerLint(s)
}

func meaning(word string) string {
	return map[string]string{
		"requires":       "What a caller must make true before the call.",
		"ensures":        "What holds of the result whenever the function returns.",
		"total_if":       "The function returns whenever this holds.",
		"panics_only_if": "The function panics only when this holds.",
		"total":          "The function never panics and always returns.",
		"never_panics":   "The function never panics.",
		"spec":           "A word that only contracts and proofs can use.",
		"ghost":          "Code for the proof only, which is not run.",
		"unsafe":         "Code whose memory safety the compiler does not check by itself.",
	}[word]
}

func isFunction(found []ide.Target) (ide.Target, bool) {
	if len(found) != 1 || found[0].Item.Kind != ide.Func || found[0].Sure == ide.Unknown {
		return ide.Target{}, false //nolint:exhaustruct_v5 // no target
	}

	return found[0], true
}

// clauses are the clauses of a function as its file writes them.
func clauses(file *ide.File, item *ide.Item) []string {
	out := make([]string, 0, len(item.Clauses))
	for _, one := range item.Clauses {
		out = append(out, file.Text[one.At.Start:one.At.End])
	}

	return out
}

func fenced(text string) string {
	fence := "```"
	for strings.Contains(text, fence) {
		fence += "`"
	}

	return fence + LanguageRattle + "\n" + text + "\n" + fence
}

//nolint:gocritic // the signature is Feature's
func (c *contracts) hover(_ context.Context, here Place) string {
	word, at := here.File.Word(here.Offset)
	if said := meaning(word); said != "" && keywordAt(here.File, word, at) {
		return "`" + word + "`: " + said
	}

	found, ok := isFunction(here.Now.At(here.File.Path, here.Offset))
	if !ok || !found.Local {
		return ""
	}

	file := here.Now.File(found.File)
	if file == nil {
		return ""
	}

	code := []string{found.Item.Signature}
	for _, one := range clauses(file, &found.Item) {
		code = append(code, indentStep+one)
	}

	out := []string{fenced(clean(strings.Join(code, "\n")))}

	for line := range strings.SplitSeq(found.Item.Doc, "\n") {
		out = append(out, escaped(line))
	}

	state := judge.NoContract
	if file.States(&found.Item) {
		state = wordStated
	}

	return strings.TrimSpace(strings.Join(out, "\n")) + "\n\nContract: " + state
}

// keywordAt says that the word is read as a keyword here, not as somebody's name.
func keywordAt(file *ide.File, word string, at ide.Span) bool {
	switch word {
	case "unsafe", "ghost":
		return true
	case "total", "never_panics":
		return strings.HasSuffix(strings.TrimSpace(file.Text[:at.Start]), "#[")
	default:
	}

	item := file.Enclosing(at.Start)
	if item == nil {
		return false
	}

	for _, one := range item.Clauses {
		if one.At.Start == at.Start {
			return true
		}
	}

	return false
}

func (c *contracts) toggle(context.Context, json.RawMessage) (any, error) {
	c.hidden.Store(!c.hidden.Load())
	c.server.Refresh("hints", viewPrefix+viewContracts)

	return nil, nil //nolint:nilnil // the protocol's answer for a command without a result
}

//nolint:gocritic // the signature is Feature's
func (c *contracts) hints(ctx context.Context, here Place, span ide.Span) []Hint {
	if !c.server.hintsWanted() {
		return nil
	}

	file := here.Now.File(here.File.Path)
	if file == nil {
		return nil
	}

	var out []Hint

	encoding := c.server.Encoding()

	for index := range file.Items {
		item := &file.Items[index]
		if item.Kind != ide.Func || item.Body.End <= span.Start || item.Body.Start >= span.End {
			continue
		}

		//nolint:exhaustruct_v5 // Calls reads the file and the body
		from := ide.Target{File: file.Path, Item: *item}
		for _, call := range here.Now.Calls(from) {
			if call.At.Start < span.Start || call.At.Start >= span.End ||
				call.To.Item.Kind != ide.Func || call.To.Sure == ide.Unknown {
				continue
			}

			label, full := c.beside(ctx, here, &call)
			if label == "" {
				continue
			}

			out = append(out, Hint{
				Label: label, Tooltip: full,
				Position:    here.Doc.Position(file.CallEnd(call.At.End), encoding),
				PaddingLeft: true, PaddingRight: false,
			})
		}
	}

	return out
}

// beside is what stands beside a call: the trust in the function, and its conditions.
//
//nolint:gocritic // the short text and the whole one
func (c *contracts) beside(ctx context.Context, here Place, call *ide.Call) (string, string) {
	file := here.Now.File(call.To.File)
	if file == nil {
		return "", ""
	}

	trust := judge.NoContract
	if file.States(&call.To.Item) {
		trust = wordStated
	}

	if !call.To.Local {
		if word := c.proof(ctx, here, call.At.Start); word != "" {
			trust = word
		}
	}

	if c.hidden.Load() {
		return trust, ""
	}

	var full []string

	for _, one := range clauses(file, &call.To.Item) {
		full = append(full, strings.Join(strings.Fields(clean(one)), " "))
	}

	label := strings.Join(append([]string{trust}, full...), " · ")
	if utf8.RuneCountInString(label) > labelRunes {
		label = string([]rune(label)[:labelRunes]) + "…"
	}

	return label, strings.Join(full, "\n")
}

// proof is the judge's word on a package call, or nothing where it has none yet.
func (c *contracts) proof(ctx context.Context, here Place, offset int) string {
	if c.judged == nil {
		return ""
	}

	raw, err := json.Marshal(hoverParams{
		TextDocument: textDocument{URI: here.Doc.URI},
		Position:     here.Doc.Position(offset, c.server.Encoding()),
	})
	if err != nil {
		return ""
	}

	reply, err := c.judged(ctx, raw)
	if said, ok := reply.(*hover); err == nil && ok {
		return trustOf(said.Contents.Value)
	}

	return ""
}

// trustOf reads the word of the proof line, and keeps that it is in doubt.
func trustOf(said string) string {
	_, line, found := strings.Cut(said, "\nProof: ")
	if !found {
		return ""
	}

	_, rest, found := strings.Cut(line, "**")

	word, after, closed := strings.Cut(rest, "**")
	if !found || !closed || word == judge.NotKnown {
		return ""
	}

	if strings.HasPrefix(after, ", but ") {
		word += ", in doubt"
	}

	return word
}

//nolint:gocritic // the signature is Feature's
func (c *contracts) actions(_ context.Context, here Place, _ ide.Span) []Action {
	item := here.File.Enclosing(here.Offset)
	if item == nil || item.Kind != ide.Func || item.Body.Start == 0 || item.Test {
		return nil
	}

	text := here.File.Text
	brace := item.Body.Start
	line := strings.LastIndexByte(text[:brace], '\n') + 1
	head := strings.LastIndexByte(text[:item.At.Start], '\n') + 1
	indent := text[head : head+len(text[head:])-len(strings.TrimLeft(text[head:], " \t"))]
	alone := strings.TrimSpace(text[line:brace]) == ""

	add := func(title, clause string, before int) Action {
		at, until, insert := before, before, clause+"\n"+indent+indentStep

		switch {
		case before != brace:
		case alone:
			at, until, insert = line, line, indent+indentStep+clause+"\n"
		default:
			at = len(strings.TrimRight(text[:brace], " \t"))
			insert = "\n" + indent + indentStep + clause + "\n" + indent
		}

		encoding := c.server.Encoding()

		return Action{
			Title: title, Kind: "refactor.rewrite", Command: nil, Preferred: false,
			Edit: &WorkspaceEdit{Changes: map[string][]TextEdit{here.Doc.URI: {{
				NewText: insert,
				Range: Range{
					Start: here.Doc.Position(at, encoding), End: here.Doc.Position(until, encoding),
				},
			}}}},
		}
	}

	first := brace

	for _, one := range item.Clauses {
		if one.Kind == "ensures" {
			first = one.At.Start

			break
		}
	}

	return []Action{
		add("Add an empty requires", "requires { ⊤ }", first),
		add("Add an empty ensures", "ensures { ⊤ }", brace),
	}
}
