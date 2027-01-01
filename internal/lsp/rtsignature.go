package lsp

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/rattlery/rtly/internal/ide"
)

const (
	methodSignature = "textDocument/signatureHelp"
	maxSignatures   = 8
)

type signatureHelp struct {
	Signatures      []signature `json:"signatures"`
	ActiveSignature int         `json:"activeSignature"`
	ActiveParameter int         `json:"activeParameter"`
}

type signature struct {
	Documentation markup           `json:"documentation"`
	Label         string           `json:"label"`
	Parameters    []parameterLabel `json:"parameters"`
}

type parameterLabel struct {
	Label string `json:"label"`
}

func (s *Server) registerSignature() {
	s.Capabilities["signatureHelpProvider"] = map[string]any{
		triggerKey: []string{"(", ","},
	}
	s.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job: Type, Langs: []string{LanguageRattle},
		Requests: map[string]Handler{methodSignature: s.signatureHelp},
	})
}

// typed is where a request of the typing features stands, when its document is open.
func (s *Server) typed(ctx context.Context, raw json.RawMessage) (Place, bool) {
	var params asked

	err := json.Unmarshal(raw, &params)
	if err != nil {
		return Place{}, false //nolint:exhaustruct_v5 // no place
	}

	doc, open := s.Document(ctx, params.TextDocument.URI)
	if !open {
		return Place{}, false //nolint:exhaustruct_v5 // no place
	}

	return s.place(
		&doc,
		doc.Offset(params.Position, s.Encoding()),
	), true
}

func (s *Server) signatureHelp(ctx context.Context, raw json.RawMessage) (any, error) {
	at, ok := s.typed(ctx, raw)
	if !ok || at.File == nil {
		return nil, nil //nolint:nilnil // the protocol's answer for nothing
	}

	call := at.Now.ArgumentAt(at.File, at.Offset)
	if len(call.Found) == 0 {
		return nil, nil //nolint:nilnil // the protocol's answer for nothing
	}

	out := signatureHelp{Signatures: nil, ActiveSignature: 0, ActiveParameter: call.Index}

	for index := range call.Found[:min(len(call.Found), maxSignatures)] {
		made := signatureOf(&call.Found[index].Item)
		if call.Member {
			made.Parameters = withoutSelf(made.Parameters)
		}

		out.Signatures = append(out.Signatures, made)
	}

	return out, nil
}

func withoutSelf(params []parameterLabel) []parameterLabel {
	if len(params) > 0 && strings.HasSuffix(params[0].Label, "self") {
		return params[1:]
	}

	return params
}

// documented is the doc comment and the contract of a declaration, as Markdown.
func documented(doc string, clauses []ide.Clause) string {
	says := make([]string, 0, len(clauses))

	for _, clause := range clauses {
		word := map[string]string{kindRequires: "Requires", kindEnsures: "Ensures"}[clause.Kind]
		if word == "" {
			word = plain(clause.Kind)
		}

		says = append(says, word+": "+code(ide.Uncommented(clause.Text)))
	}

	text := strings.Join(says, "\n\n")
	if doc = clean(doc); doc != "" {
		text = strings.TrimSpace(escaped(doc) + "\n\n" + text)
	}

	return text
}

func signatureOf(item *ide.Item) signature {
	label := ide.Uncommented(item.Signature)

	return signature{
		Documentation: markup{Kind: markdownKind, Value: documented(item.Doc, item.Clauses)},
		Label:         label,
		Parameters:    parameterLabels(label),
	}
}

// code is one line of a package's own text in a code span.
func code(text string) string {
	text = strings.Join(strings.Fields(clean(text)), " ")

	fence := "`"
	for strings.Contains(text, fence) {
		fence += "`"
	}

	return fence + " " + text + " " + fence
}

// parameterLabels splits the first bracket of a signature at its commas.
func parameterLabels(label string) []parameterLabel {
	out := []parameterLabel{}

	open := firstBracket(label)
	if open < 0 {
		return out
	}

	depth, start := 0, open+1

	for index := open; index < len(label); index++ {
		depth += nesting(label, index)

		if depth == 0 || depth == 1 && label[index] == ',' {
			if one := strings.TrimSpace(label[start:index]); one != "" {
				out = append(out, parameterLabel{Label: one})
			}

			start = index + 1
		}

		if depth == 0 {
			break
		}
	}

	return out
}

// firstBracket is where the parameters open, behind any type parameters.
func firstBracket(label string) int {
	open := strings.IndexByte(label, '(')

	generic := strings.IndexByte(label, '<')
	if generic < 0 || generic > open {
		return open
	}

	depth := 0

	for index := generic; index < len(label); index++ {
		depth += nesting(label, index)

		if depth == 0 {
			after := strings.IndexByte(label[index:], '(')
			if after < 0 {
				return -1
			}

			return index + after
		}
	}

	return -1
}

// nesting is how the byte at index changes the depth of brackets. An arrow is not one.
func nesting(label string, index int) int {
	switch label[index] {
	case '(', '[', '<', '{':
		return 1
	case ')', ']', '}':
		return -1
	case '>':
		if index > 0 && label[index-1] != '-' {
			return -1
		}

		return 0
	default:
		return 0
	}
}
