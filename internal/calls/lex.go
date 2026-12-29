package calls

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type kind int

const (
	word kind = iota
	literal
	sign
	proof
)

// token stands at the bytes from at up to end of its file.
type token struct {
	text string
	line int
	at   int
	end  int
	kind kind
}

func lex(text string) []token {
	var out []token

	line, offset := 1, 0

	for text != "" {
		size, item := next(text)
		if item.text != "" {
			item.line, item.at, item.end = line, offset, offset+size
			out = append(out, item)
		}

		line += strings.Count(text[:size], "\n")
		offset += size
		text = text[size:]
	}

	return out
}

func next(text string) (int, token) {
	if size := spaceSize(text); size > 0 {
		return size, token{text: "", line: 0, at: 0, end: 0, kind: sign}
	}

	if strings.HasPrefix(text, "/*") {
		return commentSize(text), token{text: "", line: 0, at: 0, end: 0, kind: sign}
	}

	if size := literalSize(text); size > 0 {
		return size, token{text: "0", line: 0, at: 0, end: 0, kind: literal}
	}

	if size := nameSize(text); size > 0 {
		return size, token{
			text: strings.TrimPrefix(text[:size], "r#"),
			line: 0,
			at:   0,
			end:  0,
			kind: word,
		}
	}

	size := signSize(text)

	return size, token{text: text[:size], line: 0, at: 0, end: 0, kind: sign}
}

func spaceSize(text string) int {
	pos := 0

	for pos < len(text) {
		switch {
		case strings.IndexByte(" \t\n\r\f", text[pos]) >= 0:
			pos++
		case strings.HasPrefix(text[pos:], "//"):
			end := strings.IndexByte(text[pos:], '\n')
			if end < 0 {
				return len(text)
			}

			pos += end
		default:
			return pos
		}
	}

	return pos
}

func nameSize(text string) int {
	start := 0
	if strings.HasPrefix(text, "r#") && letterSize(text[2:]) > 0 {
		start = 2
	}

	first := letterSize(text[start:])
	if first == 0 {
		return 0
	}

	return start + first + wordSize(text[start+first:])
}

func letterSize(text string) int {
	found, size := utf8.DecodeRuneInString(text)
	if found != '_' && !unicode.IsLetter(found) {
		return 0
	}

	return size
}

func wordSize(text string) int {
	for pos, found := range text {
		if found != '_' && !unicode.IsLetter(found) && !unicode.IsDigit(found) {
			return pos
		}
	}

	return len(text)
}

func signSize(text string) int {
	for _, pair := range []string{"::", "->", "=>"} {
		if strings.HasPrefix(text, pair) {
			return len(pair)
		}
	}

	_, size := utf8.DecodeRuneInString(text)

	return size
}

func commentSize(text string) int {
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
				return pos + 1
			}
		default:
		}
	}

	return len(text)
}

func literalSize(text string) int {
	if size := rawSize(text); size > 0 {
		return size
	}

	switch {
	case text[0] >= '0' && text[0] <= '9':
		return wordSize(text)
	case text[0] == '\'':
		return labelSize(text)
	case strings.HasPrefix(text, "b'") && charSize(text[1:]) > 0:
		return 1 + charSize(text[1:])
	default:
		return stringSize(text)
	}
}

// stringSize is the length of the string literal at the start of text, or 0.
func stringSize(text string) int {
	prefix := 0
	if text[0] == 'b' || text[0] == 'c' {
		prefix = 1
	}

	if !strings.HasPrefix(text[prefix:], `"`) {
		return 0
	}

	return prefix + quotedSize(text[prefix:])
}

// labelSize is the length of the character literal or label at the start of text, or 0.
func labelSize(text string) int {
	if size := charSize(text); size > 0 {
		return size
	}

	if size := wordSize(text[1:]); size > 0 {
		return 1 + size
	}

	return 0
}

func rawSize(text string) int {
	pos := 0
	if text[0] == 'b' || text[0] == 'c' {
		pos = 1
	}

	if pos >= len(text) || text[pos] != 'r' {
		return 0
	}

	hashes := len(text[pos+1:]) - len(strings.TrimLeft(text[pos+1:], "#"))
	open := pos + 1 + hashes

	if open >= len(text) || text[open] != '"' {
		return 0
	}

	end := `"` + text[pos+1:open]

	at := strings.Index(text[open+1:], end)
	if at < 0 {
		return len(text)
	}

	return open + 1 + at + len(end)
}

func quotedSize(text string) int {
	for pos := 1; pos < len(text); pos++ {
		switch text[pos] {
		case '\\':
			pos++
		case '"':
			return pos + 1
		default:
		}
	}

	return len(text)
}

// charSize is the length of the character literal at the start of text, or 0.
func charSize(text string) int {
	const shortest = len("'a'")

	if len(text) < shortest {
		return 0
	}

	var end int

	switch {
	case strings.HasPrefix(text, `'\'`):
		end = 3
	case text[1] == '\\':
		at := strings.IndexAny(text[2:], "'\n")
		if at < 1 {
			return 0
		}

		end = len(`'\`) + at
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

// source is a file without its proofs. ends holds, for every opening bracket, the place after its
// closing one, angles the place after each angle bracket, declared how often each function name is
// declared, and modPath the path of the module that the file is.
type source struct {
	declared map[string]int
	file     string
	modPath  string
	text     string
	tokens   []token
	ends     []int
	angles   []int
}

func read(file, text string) *source {
	all := lex(text)
	ends := brackets(all)
	kept := make([]token, 0, len(all))

	for pos := 0; pos < len(all); pos++ {
		open := clause(all, pos)
		if open == 0 {
			kept = append(kept, all[pos])

			continue
		}

		if all[pos].text != wordGhost {
			said := all[pos].text
			if all[pos+1].text == "*" {
				said += "*"
			}

			kept = append(kept, token{
				text: said, line: all[pos].line, at: all[pos].at, end: all[pos].end, kind: proof,
			})
		}

		pos = ends[open] - 1
	}

	return &source{
		file: file, modPath: "", text: text, declared: declared(all), tokens: kept,
		ends: brackets(kept), angles: angleEnds(kept),
	}
}

func declared(tokens []token) map[string]int {
	out := map[string]int{}

	for pos := 1; pos < len(tokens); pos++ {
		if tokens[pos-1].text == "fn" && tokens[pos].kind == word {
			out[tokens[pos].text]++
		}
	}

	return out
}

// angles holds the angle brackets still open in each bracket group.
type angles struct {
	ends   []int
	groups [][]int
}

func (a *angles) stop(at int) {
	top := len(a.groups) - 1
	for _, pos := range a.groups[top] {
		a.ends[pos] = at
	}

	a.groups[top] = a.groups[top][:0]
}

func (a *angles) read(pos int, text string) {
	a.ends[pos] = pos + 1
	top := len(a.groups) - 1

	switch text {
	case "(", "[":
		a.groups = append(a.groups, nil)
	case ")", "]":
		if top > 0 {
			a.stop(pos)
			a.groups = a.groups[:top]
		}
	case "{", "}", ";":
		a.stop(pos)
	case "<":
		a.groups[top] = append(a.groups[top], pos)
	case ">":
		if last := len(a.groups[top]) - 1; last >= 0 {
			a.ends[a.groups[top][last]] = pos + 1
			a.groups[top] = a.groups[top][:last]
		}
	default:
	}
}

// angleEnds matches every angle bracket in one pass. One that a brace, a semicolon or the end of
// its group leaves open ends there.
func angleEnds(tokens []token) []int {
	all := &angles{ends: make([]int, len(tokens)), groups: [][]int{nil}}

	for pos, item := range tokens {
		all.read(pos, item.text)
	}

	for ; len(all.groups) > 0; all.groups = all.groups[:len(all.groups)-1] {
		all.stop(len(tokens))
	}

	return all.ends
}

func brackets(tokens []token) []int {
	ends := make([]int, len(tokens))

	var open []int

	for pos, item := range tokens {
		ends[pos] = pos + 1

		switch {
		case item.kind != sign:
		case slices.Contains([]string{"(", "[", "{"}, item.text):
			ends[pos] = len(tokens)
			open = append(open, pos)
		case len(open) > 0 && slices.Contains([]string{")", "]", "}"}, item.text):
			ends[open[len(open)-1]] = pos + 1
			open = open[:len(open)-1]
		default:
		}
	}

	return ends
}

const (
	wordAsync    = "async"
	wordPub      = "pub"
	wordUnsafe   = "unsafe"
	wordConst    = "const"
	wordEnsures  = "ensures"
	wordMod      = "mod"
	wordMut      = "mut"
	wordRequires = "requires"
	wordExtern   = "extern"
	wordFor      = "for"
	wordGhost    = "ghost"
	wordImpl     = "impl"
	wordLet      = "let"
	wordSelf     = "self"
	wordStatic   = "static"
	wordTest     = "test"
	wordTrait    = "trait"
	wordType     = "type"
	wordUse      = "use"
)

const labelled = 3

// clause gives the place of the brace that opens a proof clause at pos, or 0.
func clause(tokens []token, pos int) int {
	if tokens[pos].kind != word || !opensClause(tokens, pos) {
		return 0
	}

	from := pos + 1
	if starred(tokens, pos) {
		from++
	}

	for at := from; at < min(len(tokens), from+labelled); at++ {
		if tokens[at].text == "{" {
			return at
		}

		if tokens[at].kind != word && tokens[at].text != ":" {
			return 0
		}
	}

	return 0
}

func starred(tokens []token, pos int) bool {
	text := tokens[pos].text

	return (text == wordRequires || text == wordEnsures) &&
		pos+1 < len(tokens) && tokens[pos+1].text == "*"
}

func opensClause(tokens []token, pos int) bool {
	switch tokens[pos].text {
	case wordGhost:
		return true
	case wordRequires, wordEnsures, "total_if", "panics_only_if":
		return pos > 0 && !slices.Contains([]string{"if", "match", "while"}, tokens[pos-1].text)
	case "always", "canceled", "spec":
		return pos > 0 && (slices.Contains([]string{")", "}", ">", "]"}, tokens[pos-1].text) ||
			typeEnd(tokens, pos-1))
	default:
		return false
	}
}

func typeEnd(tokens []token, pos int) bool {
	return tokens[pos].kind == word && pos > 0 &&
		(tokens[pos-1].text == "->" || tokens[pos-1].text == "::")
}
