package ide

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The words that are read in more than one place.
const (
	kwAsync  = "async"
	kwAwait  = "await"
	kwExtern = "extern"
	kwMut    = "mut"
	kwType   = "type"
	kwCrate  = "crate"
	kwSelf   = "self"
	kwMod    = "mod"
	kwGhost  = "ghost"
	kwConst  = "const"
	kwEnum   = "enum"
	kwUse    = "use"
	kwUnsafe = "unsafe"
)

type class uint8

const (
	word class = iota
	literal
	sign
	comment
)

type lexeme struct {
	start, end int
	class      class
	// open marks a comment or string that the text ends inside of.
	open bool
}

func lex(text string) []lexeme {
	out := make([]lexeme, 0, len(text)/4) //nolint:mnd // about four bytes to a lexeme

	for pos := 0; pos < len(text); {
		if strings.IndexByte(" \t\r\n\f", text[pos]) >= 0 {
			pos++

			continue
		}

		made := next(text[pos:])
		made.start, made.end = pos, pos+made.end
		out = append(out, made)
		pos = made.end
	}

	return out
}

// next reads the lexeme at the start of text, whose end it gives as a length.
func next(text string) lexeme {
	switch {
	case strings.HasPrefix(text, "//"):
		size := strings.IndexByte(text, '\n')
		if size < 0 {
			size = len(text)
		}

		return lexeme{start: 0, end: size, class: comment, open: false}
	case strings.HasPrefix(text, "/*"):
		return blockComment(text)
	default:
	}

	if made, ok := quoted(text); ok {
		return made
	}

	if size := nameSize(text); size > 0 {
		return lexeme{start: 0, end: size, class: word, open: false}
	}

	for _, pair := range []string{"::", "->", "=>"} {
		if strings.HasPrefix(text, pair) {
			return lexeme{start: 0, end: len(pair), class: sign, open: false}
		}
	}

	_, size := utf8.DecodeRuneInString(text)

	return lexeme{start: 0, end: size, class: sign, open: false}
}

func blockComment(text string) lexeme {
	depth := 0

	for pos := 0; pos+1 < len(text); pos++ {
		switch text[pos : pos+2] {
		case "/*":
			depth++
			pos++
		case "*/":
			depth--
			pos++

			if depth == 0 {
				return lexeme{start: 0, end: pos + 1, class: comment, open: false}
			}
		default:
		}
	}

	return lexeme{start: 0, end: len(text), class: comment, open: true}
}

// quoted reads a number, a character, a label or a string.
func quoted(text string) (lexeme, bool) {
	made := lexeme{start: 0, end: 0, class: literal, open: false}
	if text[0] >= '0' && text[0] <= '9' {
		made.end = wordSize(text)

		return made, true
	}

	prefix := 0
	if text[0] == 'b' || text[0] == 'c' {
		prefix = 1
	}

	made.end, made.open = literalSize(text[prefix:], prefix)
	if made.end == 0 {
		return made, false
	}

	made.end += prefix

	return made, true
}

func literalSize(rest string, prefix int) (int, bool) {
	switch {
	case strings.HasPrefix(rest, "'"):
		size := charSize(rest)
		if size == 0 && prefix == 0 {
			size = 1 + wordSize(rest[1:])
		}

		return size, false
	case strings.HasPrefix(rest, `"`):
		return stringSize(rest)
	case strings.HasPrefix(rest, "r"):
		return rawSize(rest)
	default:
		return 0, false
	}
}

// charSize is the length of the character literal at the start of text, or 0.
func charSize(text string) int {
	const shortest = len("'a'")

	if len(text) < shortest {
		return 0
	}

	var end int

	switch {
	case text[1] == '\\':
		at := strings.IndexAny(text[shortest:], "'\n")
		if at < 0 {
			return 0
		}

		end = shortest + at
	case text[1] != '\'' && text[1] != '\n':
		_, size := utf8.DecodeRuneInString(text[1:])
		end = 1 + size
	default:
		return 0
	}

	if end >= len(text) || text[end] != '\'' {
		return 0
	}

	return end + 1
}

func stringSize(text string) (int, bool) {
	for pos := 1; pos < len(text); pos++ {
		switch text[pos] {
		case '\\':
			pos++
		case '"':
			return pos + 1, false
		default:
		}
	}

	return len(text), true
}

// rawSize is the length of a raw string from its r, or 0.
func rawSize(text string) (int, bool) {
	hashes := len(text[1:]) - len(strings.TrimLeft(text[1:], "#"))
	open := 1 + hashes

	if open >= len(text) || text[open] != '"' {
		return 0, false
	}

	end := `"` + text[1:open]

	at := strings.Index(text[open+1:], end)
	if at < 0 {
		return len(text), true
	}

	return open + 1 + at + len(end), false
}

func nameSize(text string) int {
	start := 0
	if strings.HasPrefix(text, "r#") {
		start = 2
	}

	first, size := utf8.DecodeRuneInString(text[start:])
	if first != '_' && !unicode.IsLetter(first) {
		return 0
	}

	return start + size + wordSize(text[start+size:])
}

func wordSize(text string) int {
	for pos, found := range text {
		if found != '_' && !unicode.IsLetter(found) && !unicode.IsDigit(found) {
			return pos
		}
	}

	return len(text)
}

func keyword(name string) bool {
	return slices.Contains([]string{
		"as", kwAsync, kwAwait, "break", kwConst, "continue", kwCrate, "default", "else", kwEnum,
		kwExtern, "false", "fn", "for", kwGhost, "if", "impl", "in", "let", "loop", "match", kwMod,
		"move", kwMut, "pub", "ref", "return", kwSelf, "static", "struct", "super", "trait", "true",
		kwType, "union", kwUnsafe, kwUse, "where", "while",
	}, name)
}

// Tokens names the words of the file and what each is.
func (f *File) Tokens() []Token {
	declared := make(map[int]Kind, len(f.Items))
	for index := range f.Items {
		declared[f.Items[index].At.Start] = f.Items[index].Kind
	}

	proofs, ghosts := f.proofSpans(), f.ghostSpans()
	all := lex(f.Text)
	out := []Token{}

	for pos, one := range all {
		name := f.Text[one.start:one.end]
		kind, declares := declared[one.start]

		if one.class != word || !declares && keyword(name) {
			continue
		}

		if !declares {
			kind = guess(f.Text, all, pos)
		}

		out = append(out, Token{
			At: Span{Start: one.start, End: one.end}, Kind: kind, Declares: declares,
			Ghost: within(ghosts, one.start), Proof: within(proofs, one.start),
			Hole: within(f.Holes, one.start),
		})
	}

	return out
}

// guess tells what a word names from what stands beside it.
func guess(text string, all []lexeme, pos int) Kind {
	beside := func(at int) string {
		if at < 0 || at >= len(all) {
			return ""
		}

		return text[all[at].start:all[at].end]
	}

	first, _ := utf8.DecodeRuneInString(beside(pos))

	switch {
	case beside(pos+1) == "!":
		return Macro
	case beside(pos+1) == "::":
		return Module
	case unicode.IsUpper(first):
		return Struct
	case beside(pos+1) == "(":
		return Func
	case beside(pos-1) == ".":
		return Field
	default:
		return Local
	}
}

func (f *File) proofSpans() []Span {
	var out []Span

	for index := range f.Items {
		for _, clause := range f.Items[index].Clauses {
			out = append(out, clause.At)
		}
	}

	return out
}

func (f *File) ghostSpans() []Span {
	var out []Span

	for index := range f.Items {
		if f.Items[index].Ghost {
			out = append(out, f.Items[index].Whole)
		}
	}

	return out
}

func within(spans []Span, offset int) bool {
	return slices.ContainsFunc(spans, func(one Span) bool {
		return one.Start <= offset && offset < one.End
	})
}
