package lsp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/rattlery/rtly/internal/calls"
	"github.com/rattlery/rtly/internal/judge"
	"github.com/rattlery/rtly/internal/lock"
)

const methodHover = "textDocument/hover"

type hoverParams struct {
	TextDocument textDocument `json:"textDocument"`
	Position     Position     `json:"position"`
}

type span struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

type markup struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

type hover struct {
	Contents markup `json:"contents"`
	Range    span   `json:"range"`
}

// ServeRattle adds the hover on a call into a locked package. client gives a client for one round
// of reading what is proved, which happens in the background until ctx ends.
func (s *Server) ServeRattle(ctx context.Context, client Connect) {
	s.hub = s.guarded(client)
	rattle := newRattle(s, s.hub)
	s.proofState = rattle.state
	before := s.Requests[methodHover]

	s.Capabilities["hoverProvider"] = true
	s.Requests[methodHover] = func(ctx context.Context, raw json.RawMessage) (any, error) {
		var params hoverParams

		err := json.Unmarshal(raw, &params)
		if err != nil {
			return nil, &Error{Code: codeInvalidParams, Message: err.Error()}
		}

		doc, open := s.Document(ctx, params.TextDocument.URI)

		switch {
		case open && filepath.Ext(doc.Path) == RattleExtension:
			return rattle.hover(ctx, &doc, params.Position)
		case before != nil:
			return before(ctx, raw)
		default:
			return nil, nil //nolint:nilnil // the protocol's answer for no hover
		}
	}
	s.Listeners = append(s.Listeners, rattle.changed)

	go rattle.run(ctx)
}

// openSources is the unsaved text of the open .rt files of a folder, by slash path.
func (s *Server) openSources(dir string) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := map[string]string{}

	for _, doc := range s.open {
		if name, ok := within(dir, doc.Path); ok && filepath.Ext(name) == RattleExtension {
			out[name] = doc.Text
		}
	}

	return out
}

// within is the slash path of a file below a folder.
func within(dir, path string) (string, bool) {
	name, err := filepath.Rel(dir, path)
	if err != nil || !filepath.IsLocal(name) {
		return "", false
	}

	return filepath.ToSlash(name), true
}

// judged gives the package call at a place and what is proved of it, nil where there is none.
func (r *rattle) judged(doc *Document, position Position) (*called, judge.Answer, error) {
	var none judge.Answer

	dir, known := r.server.ProjectDir(doc.URI)
	if !known {
		return nil, none, nil
	}

	name, inside := within(dir, doc.Path)
	if !inside {
		return nil, none, nil
	}

	texts := r.server.openSources(dir)
	// The offset is into this text, whatever the editor has sent since.
	texts[name] = doc.Text

	found, err := r.project(dir).lookUp(texts, name, doc.Offset(position, r.server.Encoding()))
	if err != nil || found == nil {
		return nil, none, err
	}

	return found, r.proof(dir, found), nil
}

// state is the proof word of the package call at a place, "" where none is known.
func (r *rattle) state(ctx context.Context, uri string, position Position) string {
	doc, open := r.server.Document(ctx, uri)
	if !open || filepath.Ext(doc.Path) != RattleExtension {
		return ""
	}

	found, proof, err := r.judged(&doc, position)

	switch {
	case err != nil || found == nil || proof.Word == judge.NotKnown:
		return ""
	case len(proof.Doubts) > 0:
		return proof.Word + inDoubt
	default:
		return proof.Word
	}
}

func (r *rattle) hover(ctx context.Context, doc *Document, position Position) (any, error) {
	found, proof, err := r.judged(doc, position)
	if err != nil || found == nil {
		return nil, err
	}

	if dir, known := r.server.ProjectDir(
		doc.URI,
	); known && proof.Reason == stillReading &&
		r.await(ctx, dir, found) {
		proof = r.proof(dir, found)
	}

	encoding := r.server.Encoding()

	return &hover{
		Contents: markup{Kind: "markdown", Value: hoverText(found, &proof)},
		Range: span{
			Start: doc.Position(found.use.Start, encoding),
			End:   doc.Position(found.use.End, encoding),
		},
	}, nil
}

// called is the call at a place in a document.
type called struct {
	item  calls.Function
	stamp string
	use   calls.Use
	row   lock.Package
}

func hoverText(found *called, proof *judge.Answer) string {
	declaration := "Its declaration is not shown, since several could be meant."

	// Cleaned before the fence is sized, or a hidden character could later close it.
	if text := clean(found.item.Declaration); text != "" {
		fence := "```"
		for strings.Contains(text, fence) {
			fence += "`"
		}

		declaration = fence + LanguageRattle + "\n" + text + "\n" + fence
	}

	return "`" + strings.ReplaceAll(plain(found.use.Function), "`", "") + "` from " +
		escaped(found.use.Package) + " " + escaped(found.use.Version) + "\n\n" + declaration +
		"\n\n" + proofLine(found.use.Version, proof)
}

// proofLine keeps each doubt on the line of the word it is about.
func proofLine(version string, answer *judge.Answer) string {
	line := "Proof: "
	if answer.Word != judge.NotKnown {
		// What is known is of the published version, never of what this machine builds.
		line += escaped(version) + " as published: "
	}

	line += "**" + answer.Word + "**"
	if len(answer.Doubts) > 0 {
		line += ", but " + escaped(strings.Join(answer.Doubts, "; "))
	}

	line += " (" + escaped(answer.Reason) + ")"

	if answer.AsOf != "" {
		line += ", offline, as known on " + escaped(answer.AsOf)
	}

	if answer.Warning != "" {
		line += "\n\n" + escaped(answer.Warning)
	}

	return line
}

// escaped keeps text from the hub or a package to one line of plain words, none of them a link.
func escaped(text string) string {
	words := strings.Fields(clean(text))

	for idx, word := range words {
		words[idx] = plainWord(word)
	}

	return strings.Join(words, " ")
}

// linkable finds what an editor may turn into a link without any markup.
var linkable = regexp.MustCompile(`[.:@][\pL\pN/]|(?i:www)\.[-_]`)

// plainWord puts a word that may be linked in a code span, which no editor links.
func plainWord(word string) string {
	if linkable.MatchString(word) {
		// Brackets and commas link nothing, so they stay outside the span.
		core := strings.TrimLeft(word, "(")
		lead := word[:len(word)-len(core)]
		word = strings.TrimRight(core, "),;:.")
		tail := core[len(word):]

		fence := "`"
		for strings.Contains(word, fence) {
			fence += "`"
		}

		if strings.HasPrefix(word, "`") || strings.HasSuffix(word, "`") {
			word = " " + word + " "
		}

		return lead + fence + word + fence + tail
	}

	out := make([]rune, 0, len(word))

	for _, char := range word {
		if strings.ContainsRune("\\`*_[]<>#|~&", char) {
			out = append(out, '\\')
		}

		out = append(out, char)
	}

	return string(out)
}
