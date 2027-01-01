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
	kindEnsures   = "ensures"
	kindRequires  = "requires"
	wordGhost     = "ghost"
	cmdConditions = "rattlery.server.conditions"
	viewContracts = "contracts"
	labelRunes    = 80
	indentStep    = "    "
	inDoubt       = ", in doubt"
)

// contracts shows what functions state.
type contracts struct {
	server *Server
	// hidden turns off the conditions shown beside calls.
	hidden atomic.Bool
}

func registerContracts(server *Server) {
	self := &contracts{server: server, hidden: atomic.Bool{}}
	server.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job: Look, Langs: []string{LanguageRattle}, Hover: self.hover, Hints: self.hints,
	})
	server.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job: Type, Langs: []string{LanguageRattle}, Actions: self.actions,
	})
	server.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job:      Packages,
		Commands: map[string]Handler{cmdConditions: self.toggle},
		Views: map[string]func(context.Context, ViewAsk) (Page, error){
			viewContracts: self.view,
		},
	})
	registerLint(server)
}

func meaning(word string) string {
	return map[string]string{
		kindRequires:     "What a caller must make true before the call.",
		kindEnsures:      "What holds of the result whenever the function returns.",
		"total_if":       "The function returns whenever this holds.",
		"panics_only_if": "The function panics only when this holds.",
		"total":          "The function never panics and always returns.",
		"never_panics":   "The function never panics.",
		"spec":           "A word that only contracts and proofs can use.",
		wordGhost:        "Code for the proof only, which is not run.",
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
func (*contracts) hover(_ context.Context, here Place) string {
	word, at := here.File.Word(here.Offset)
	if said := meaning(word); said != "" && keywordAt(here.File, word, at) {
		out := "`" + word + "`: " + said
		if rule := ruleAt(here.File, at.Start); rule != "" {
			out += "\n\n" + rule
		}

		return out
	}

	found, ok := isFunction(here.Now.At(here.File.Path, here.Offset))
	if !ok {
		return ""
	}

	if !found.Local {
		return functionWords(&found.Item)
	}

	file := here.Now.File(found.File)
	if file == nil {
		return ""
	}

	lines := []string{found.Item.Signature}
	for _, one := range clauses(file, &found.Item) {
		lines = append(lines, indentStep+one)
	}

	said := ownText(ownFunction{
		code: strings.Join(lines, "\n"), doc: found.Item.Doc, stated: file.States(&found.Item),
	})
	if words := functionWords(&found.Item); words != "" {
		said += "\n\n" + words
	}

	return said
}

// keywordAt says that the word is read as a keyword here, not as somebody's name.
func keywordAt(file *ide.File, word string, span ide.Span) bool {
	switch word {
	case "unsafe", wordGhost:
		return true
	case "total", "never_panics":
		return strings.HasSuffix(strings.TrimSpace(file.Text[:span.Start]), "#[")
	default:
	}

	item := file.Enclosing(span.Start)
	if item == nil {
		return false
	}

	for _, one := range item.Clauses {
		if one.At.Start == span.Start {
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

	for index := range file.Items {
		item := &file.Items[index]
		if item.Kind != ide.Func || item.Body.End <= span.Start || item.Body.Start >= span.End {
			continue
		}

		out = append(out, c.callHints(ctx, here, file, item, span)...)
	}

	return out
}

//nolint:gocritic // a Place is passed by value, as Feature does
func (c *contracts) callHints(
	ctx context.Context, here Place, file *ide.File, item *ide.Item, span ide.Span,
) []Hint {
	var out []Hint

	encoding := c.server.Encoding()

	//nolint:exhaustruct_v5 // Calls reads the file and the body
	from := ide.Target{File: file.Path, Item: *item}

	calls := here.Now.Calls(from)
	for index := range calls {
		call := &calls[index]
		if call.At.Start < span.Start || call.At.Start >= span.End ||
			call.To.Item.Kind != ide.Func || call.To.Sure == ide.Unknown {
			continue
		}

		label, full := c.beside(ctx, here, call)
		if label == "" {
			continue
		}

		out = append(out, Hint{
			Label: label, Tooltip: full,
			Position:    here.Doc.Position(file.CallEnd(call.At.End), encoding),
			PaddingLeft: true, PaddingRight: false,
		})
	}

	return out
}

// beside is what stands beside a call: the trust in the function, and its conditions.
//
//nolint:gocritic,revive // the short text and the whole one, which nonamedreturns keeps unnamed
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
		full = append(full, strings.Join(strings.Fields(clean(ide.Uncommented(one))), " "))
	}

	label := strings.Join(append([]string{trust}, full...), " · ")
	if utf8.RuneCountInString(label) > labelRunes {
		label = string([]rune(label)[:labelRunes]) + "…"
	}

	return label, strings.Join(full, "\n")
}

// proof is the judge's word on a package call, or nothing where it has none yet.
//
//nolint:gocritic // a Place is passed by value, as Feature does
func (c *contracts) proof(ctx context.Context, here Place, offset int) string {
	if c.server.proofState == nil {
		return ""
	}

	return c.server.proofState(ctx, here.Doc.URI, here.Doc.Position(offset, c.server.Encoding()))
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
		start, until, insert := before, before, clause+"\n"+indent+indentStep

		switch {
		case before != brace:
		case alone:
			start, until, insert = line, line, indent+indentStep+clause+"\n"
		default:
			start = len(strings.TrimRight(text[:brace], " \t"))
			insert = "\n" + indent + indentStep + clause + "\n" + indent
		}

		encoding := c.server.Encoding()

		return Action{
			Title: title, Kind: "refactor.rewrite", Command: nil, Preferred: false,
			Edit: &WorkspaceEdit{Changes: map[string][]TextEdit{here.Doc.URI: {{
				NewText: insert,
				Range: Range{
					Start: here.Doc.Position(
						start,
						encoding,
					),
					End: here.Doc.Position(until, encoding),
				},
			}}}},
		}
	}

	first := brace

	for _, one := range item.Clauses {
		if one.Kind == kindEnsures {
			first = one.At.Start

			break
		}
	}

	return []Action{
		add("Add an empty requires", "requires { ⊤ }", first),
		add("Add an empty ensures", "ensures { ⊤ }", brace),
	}
}
