package lsp

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rattlery/rtly/internal/ide"
)

const (
	methodDocumentSymbol = "textDocument/documentSymbol"
	methodFolds          = "textDocument/foldingRange"
	methodSelection      = "textDocument/selectionRange"
	methodTokens         = "textDocument/semanticTokens/full"
	methodLinks          = "textDocument/documentLink"
	methodHoles          = "rattlery/holes"
	viewModules          = "modules"
)

// The kinds of folding ranges, of which contract and proof are our own.
const (
	foldContract = "contract"
	foldProof    = "proof"
	foldImports  = "imports"
	foldComment  = "comment"
)

// The symbol kinds of the protocol.
const (
	symbolModule    = 2
	symbolClass     = 5
	symbolMethod    = 6
	symbolField     = 8
	symbolEnum      = 10
	symbolInterface = 11
	symbolFunction  = 12
	symbolVariable  = 13
	symbolConstant  = 14
	symbolMember    = 22
	symbolStruct    = 23
)

type shapeParams struct {
	TextDocument textDocument `json:"textDocument"`
	URI          string       `json:"uri"`
	Positions    []Position   `json:"positions"`
}

type lexClass uint8

const (
	lexWord lexClass = iota
	lexLiteral
	lexSign
	lexComment
)

type lexeme struct {
	At    ide.Span
	Class lexClass
}

// scanSource cuts a source into words, literals, signs and comments, without the white space.
func scanSource(text string) []lexeme {
	var out []lexeme

	for offset := 0; offset < len(text); {
		char, size := utf8.DecodeRuneInString(text[offset:])
		if unicode.IsSpace(char) {
			offset += size

			continue
		}

		one := scanOne(text[offset:])
		one.At = ide.Span{Start: offset, End: offset + one.At.End}
		out = append(out, one)
		offset = one.At.End
	}

	return out
}

// leading is a lexeme at the start of a text.
func leading(class lexClass, length int) lexeme {
	return lexeme{At: ide.Span{Start: 0, End: length}, Class: class}
}

// scanOne is what a text that does not start with white space starts with.
func scanOne(text string) lexeme {
	switch {
	case strings.HasPrefix(text, "//"):
		line, _, _ := strings.Cut(text, "\n")

		return leading(lexComment, len(strings.TrimRight(line, "\r")))
	case strings.HasPrefix(text, "/*"):
		return leading(lexComment, blockComment(text))
	default:
	}

	if length := quoted(text); length > 0 {
		return leading(lexLiteral, length)
	}

	if length := scanWord(text); length > 0 {
		if isDigit(text, 0) {
			return leading(lexLiteral, length)
		}

		return leading(lexWord, length)
	}

	for _, sign := range []string{"::", "->", "=>", "<=", ">=", "<<"} {
		if strings.HasPrefix(text, sign) {
			return leading(lexSign, len(sign))
		}
	}

	_, size := utf8.DecodeRuneInString(text)

	return leading(lexSign, size)
}

// scanWord is the length of the word or number a text starts with, or zero.
func scanWord(text string) int {
	start := 0
	if strings.HasPrefix(text, "r#") {
		start = len("r#")
	}

	end := start + wordLength(text[start:])
	if end == start {
		return 0
	}

	// A point followed by a digit belongs to the number.
	if isDigit(text, 0) && strings.HasPrefix(text[end:], ".") && isDigit(text, end+1) {
		end += 1 + wordLength(text[end+1:])
	}

	return end
}

func isDigit(text string, offset int) bool {
	return offset < len(text) && text[offset] >= '0' && text[offset] <= '9'
}

func wordLength(text string) int {
	end := strings.IndexFunc(text, func(char rune) bool {
		return char != '_' && !unicode.IsLetter(char) && !unicode.IsDigit(char)
	})
	if end < 0 {
		return len(text)
	}

	return end
}

// Block comments nest.
func blockComment(text string) int {
	depth := 0

	for index := 0; index+1 < len(text); index++ {
		switch text[index : index+len("/*")] {
		case "/*":
			depth++
			index++
		case "*/":
			depth--
			index++

			if depth == 0 {
				return index + 1
			}
		default:
		}
	}

	return len(text)
}

// quoted is the length of the string or character a text starts with, or zero.
func quoted(text string) int {
	start := 0
	if strings.HasPrefix(text, "b") {
		start = 1
	}

	if raw, found := strings.CutPrefix(text[start:], "r"); found {
		return rawQuoted(text, raw)
	}

	if !opensQuote(text[start:]) {
		return 0
	}

	for index := start + 1; index < len(text); index++ {
		switch text[index] {
		case '\\':
			index++
		case text[start]:
			return index + 1
		default:
		}
	}

	return len(text)
}

// A raw string closes with a quote and as many hashes as opened it. raw is what follows its r.
func rawQuoted(text, raw string) int {
	body := strings.TrimLeft(raw, "#")
	if !strings.HasPrefix(body, "\"") {
		return 0
	}

	closing := "\"" + raw[:len(raw)-len(body)]

	end := strings.Index(body[1:], closing)
	if end < 0 {
		return len(text)
	}

	return len(text) - len(body) + 1 + end + len(closing)
}

// A single quote that opens no character belongs to a lifetime.
func opensQuote(text string) bool {
	if strings.HasPrefix(text, "\"") || strings.HasPrefix(text, `'\`) {
		return true
	}

	after, found := strings.CutPrefix(text, "'")
	if !found {
		return false
	}

	_, size := utf8.DecodeRuneInString(after)

	return strings.HasPrefix(after[size:], "'")
}

// shaped is one open source as every request of its shape reads it.
type shaped struct {
	file *ide.File
	// match holds, for the place of a bracket, the place of its partner.
	match    map[int]int
	encoding Encoding
	doc      Document
	lines    []int
	lexemes  []lexeme
}

type shapeAnswer func(context.Context, *shaped, *shapeParams) any

func registerShape(server *Server) {
	server.Capabilities["documentSymbolProvider"] = true
	server.Capabilities["foldingRangeProvider"] = true
	server.Capabilities["selectionRangeProvider"] = true
	server.Capabilities["documentLinkProvider"] = map[string]any{}
	server.Capabilities["semanticTokensProvider"] = map[string]any{
		"legend": map[string]any{
			"tokenTypes": tokenTypes(), "tokenModifiers": tokenModifiers(),
		},
		"full": true,
	}

	server.Register(Feature{
		Job:   Look,
		Langs: []string{LanguageRattle, LanguageAntt},
		Hover: nil, Complete: nil, Actions: nil, Lenses: nil, Changed: nil, Commands: nil,
		Hints: server.parameterHints,
		Requests: map[string]Handler{
			methodDocumentSymbol: server.shapeHandler(outline),
			methodFolds:          server.shapeHandler(folds),
			methodSelection:      server.shapeHandler(selections),
			methodTokens:         server.shapeHandler(server.semanticTokens),
			methodLinks:          server.shapeHandler(server.links),
			methodHoles:          server.shapeHandler(holes),
		},
		Views: map[string]func(context.Context, ViewAsk) (Page, error){viewModules: server.modules},
	})
}

// shapeHandler answers for an open source, and with nothing for any other document.
func (s *Server) shapeHandler(answer shapeAnswer) Handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var params shapeParams

		err := json.Unmarshal(raw, &params)
		if err != nil {
			return nil, &Error{Code: codeInvalidParams, Message: err.Error()}
		}

		doc, open := s.Document(ctx, cmp.Or(params.TextDocument.URI, params.URI))
		if !open || langOf(doc.Path) == "" || langOf(doc.Path) == langToml {
			return nil, nil
		}

		return answer(ctx, newShaped(&doc, s.Encoding()), &params), nil
	}
}

func newShaped(doc *Document, encoding Encoding) *shaped {
	out := &shaped{
		file: ide.Read(doc.Path, doc.Text), doc: *doc, encoding: encoding,
		lines: lineStarts(doc.Text), lexemes: scanSource(doc.Text), match: map[int]int{},
	}
	out.matchBrackets()

	return out
}

func lineStarts(text string) []int {
	out := []int{0}

	for index := range len(text) {
		char := text[index]
		if char == '\n' || char == '\r' && !strings.HasPrefix(text[index+1:], "\n") {
			out = append(out, index+1)
		}
	}

	return out
}

func (d *shaped) matchBrackets() {
	var open []int

	partner := map[string]string{")": "(", "]": "[", "}": "{"}

	for index := range d.lexemes {
		switch sign := d.sign(index); sign {
		case "(", "[", "{":
			open = append(open, index)
		case ")", "]", "}":
			for depth := len(open) - 1; depth >= 0; depth-- {
				if d.sign(open[depth]) == partner[sign] {
					d.match[open[depth]], d.match[index] = index, open[depth]
					open = open[:depth]

					break
				}
			}
		default:
		}
	}
}

func (d *shaped) text(at ide.Span) string { return d.doc.Text[at.Start:at.End] }

// sign is the text of the sign at a place among the lexemes, and nothing for anything else.
func (d *shaped) sign(index int) string {
	if index < 0 || index >= len(d.lexemes) || d.lexemes[index].Class != lexSign {
		return ""
	}

	return d.text(d.lexemes[index].At)
}

func (d *shaped) word(index int) string {
	if index < 0 || index >= len(d.lexemes) || d.lexemes[index].Class != lexWord {
		return ""
	}

	return d.text(d.lexemes[index].At)
}

// lexemeAt is the place of the first lexeme that starts at the offset or later.
func (d *shaped) lexemeAt(offset int) int {
	return sort.Search(
		len(d.lexemes),
		func(index int) bool { return d.lexemes[index].At.Start >= offset },
	)
}

func (d *shaped) line(offset int) int {
	return sort.SearchInts(d.lines, offset+1) - 1
}

func (d *shaped) position(offset int) Position {
	offset = min(max(offset, 0), len(d.doc.Text))
	line := d.line(offset)
	out := Position{Line: line, Character: 0}

	for index, char := range d.doc.Text[d.lines[line]:] {
		if d.lines[line]+index+utf8.RuneLen(char) > offset || char == '\r' || char == '\n' {
			break
		}

		out.Character += d.encoding.width(char)
	}

	return out
}

func (d *shaped) rangeOf(at ide.Span) Range {
	return Range{Start: d.position(at.Start), End: d.position(at.End)}
}

type documentSymbol struct {
	Name           string           `json:"name"`
	Detail         string           `json:"detail,omitempty"`
	Children       []documentSymbol `json:"children,omitempty"`
	Range          Range            `json:"range"`
	SelectionRange Range            `json:"selectionRange"`
	Kind           int              `json:"kind"`
}

func outline(_ context.Context, doc *shaped, _ *shapeParams) any {
	items := slices.Clone(doc.file.Items)
	slices.SortStableFunc(items, func(one, other ide.Item) int {
		return cmp.Compare(one.Whole.Start, other.Whole.Start)
	})

	return doc.symbols(items, len(doc.doc.Text)).list
}

type nested struct {
	list  []documentSymbol
	taken int
}

// symbols nests the items that start before end, and gives how many it took.
func (d *shaped) symbols(items []ide.Item, end int) nested {
	out := []documentSymbol{}
	taken := 0

	for taken < len(items) && items[taken].Whole.Start < end {
		item := &items[taken]
		below := d.symbols(items[taken+1:], item.Whole.End)
		whole := ide.Span{Start: item.Whole.Start, End: max(item.Whole.End, item.At.End)}
		name := item.Name

		if item.Kind == ide.Impl {
			name = "impl " + name
		}

		out = append(out, documentSymbol{
			Name: name, Detail: contractMark(item), Children: below.list,
			Range: d.rangeOf(whole), SelectionRange: d.rangeOf(item.At), Kind: symbolKind(item),
		})
		taken += below.taken + 1
	}

	return nested{list: out, taken: taken}
}

// contractMark says which clauses a function states.
func contractMark(item *ide.Item) string {
	var kinds []string

	for _, clause := range item.Clauses {
		if !slices.Contains(kinds, clause.Kind) {
			kinds = append(kinds, clause.Kind)
		}
	}

	if len(kinds) == 0 {
		return ""
	}

	return "states " + strings.Join(kinds, ", ")
}

func symbolKind(item *ide.Item) int {
	if item.Kind == ide.Func && item.Container != "" {
		return symbolMethod
	}

	kinds := map[ide.Kind]int{
		ide.Func: symbolFunction, ide.Struct: symbolStruct, ide.Enum: symbolEnum,
		ide.Variant: symbolMember, ide.Field: symbolField, ide.Trait: symbolInterface,
		ide.Impl: symbolClass, ide.Module: symbolModule, ide.Const: symbolConstant,
		ide.Alias: symbolClass, ide.Macro: symbolFunction, ide.Spec: symbolFunction,
		ide.Lemma: symbolFunction, ide.Proof: symbolFunction,
	}

	return cmp.Or(kinds[item.Kind], symbolVariable)
}

type foldingRange struct {
	Kind      string `json:"kind,omitempty"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
}

// folding keeps one range for each first line, since editors take no more.
type folding map[int]foldingRange

// add keeps the range unless an earlier one starts on its line.
func (f folding) add(kind string, first, last int) {
	if _, taken := f[first]; !taken && last > first {
		f[first] = foldingRange{Kind: kind, StartLine: first, EndLine: last}
	}
}

func folds(_ context.Context, doc *shaped, _ *shapeParams) any {
	out := folding{}

	if doc.file.Lang == ide.AnTT {
		doc.indented(out)
	} else {
		doc.contractFolds(out)
		doc.proofFolds(out)
		doc.importFolds(out)
		doc.commentFolds(out)
		doc.blockFolds(out)
	}

	list := make([]foldingRange, 0, len(out))
	for _, one := range out {
		list = append(list, one)
	}

	slices.SortFunc(list, func(one, other foldingRange) int {
		return cmp.Compare(one.StartLine, other.StartLine)
	})

	return list
}

// A contract folds from the line before it, so that the signature stays in sight.
func (d *shaped) contractFolds(out folding) {
	for index := range d.file.Items {
		clauses := d.file.Items[index].Clauses
		if len(clauses) == 0 {
			continue
		}

		start := clauses[0].At.Start
		first := d.line(start)

		if strings.TrimSpace(d.doc.Text[d.lines[first]:start]) == "" {
			first--
		}

		end := clauses[len(clauses)-1].At.End
		last := d.line(end - 1)
		rest, _, _ := strings.Cut(d.doc.Text[end:], "\n")

		if strings.HasPrefix(strings.TrimSpace(rest), "{") {
			last--
		}

		out.add(foldContract, max(first, 0), last)
	}
}

// Proofs are lemmas, ghost items and ghost blocks.
func (d *shaped) proofFolds(out folding) {
	for index := range d.file.Items {
		item := &d.file.Items[index]
		if item.Ghost || item.Kind == ide.Lemma || item.Kind == ide.Proof {
			out.add(foldProof, d.line(item.At.Start), d.line(max(item.Whole.End-1, 0))-1)
		}
	}

	for index := range d.lexemes {
		if d.word(index) == "ghost" && d.sign(index+1) == "{" {
			if closed, ok := d.match[index+1]; ok {
				out.add(foldProof, d.line(d.lexemes[index].At.Start),
					d.line(d.lexemes[closed].At.Start)-1)
			}
		}
	}
}

// uses is the span of every use declaration, from its first word to its end.
func (d *shaped) uses() []ide.Span {
	var out []ide.Span

	for index := 0; index < len(d.lexemes); index++ {
		if d.word(index) != "use" {
			continue
		}

		start := d.lexemes[index].At.Start
		if d.word(index-1) == "pub" {
			start = d.lexemes[index-1].At.Start
		}

		for index+1 < len(d.lexemes) && d.sign(index) != ";" {
			index++
		}

		out = append(out, ide.Span{Start: start, End: d.lexemes[index].At.End})
	}

	return out
}

// lineRuns joins spans of lines that touch. They are added in the order of their first lines.
type lineRuns [][2]int

func (r lineRuns) with(first, last int) lineRuns {
	if count := len(r); count > 0 && first <= r[count-1][1]+1 {
		r[count-1][1] = max(r[count-1][1], last)

		return r
	}

	return append(r, [2]int{first, last})
}

func (r lineRuns) addTo(out folding, kind string) {
	for _, run := range r {
		out.add(kind, run[0], run[1])
	}
}

func (d *shaped) importFolds(out folding) {
	var found lineRuns

	for _, one := range d.uses() {
		found = found.with(d.line(one.Start), d.line(one.End-1))
	}

	found.addTo(out, foldImports)
}

func (d *shaped) commentFolds(out folding) {
	var found lineRuns

	for _, one := range d.lexemes {
		first := d.line(one.At.Start)
		if one.Class == lexComment &&
			strings.TrimSpace(d.doc.Text[d.lines[first]:one.At.Start]) == "" {
			found = found.with(first, d.line(one.At.End-1))
		}
	}

	found.addTo(out, foldComment)
}

// The closing bracket stays in sight.
func (d *shaped) blockFolds(out folding) {
	for index, one := range d.lexemes {
		if closed, ok := d.match[index]; ok && closed > index {
			out.add("", d.line(one.At.Start), d.line(d.lexemes[closed].At.Start)-1)
		}
	}
}

type indentedBlock struct{ first, last int }

// AnTT blocks are what is indented below a line. In a proof file they are proofs.
func (d *shaped) indented(out folding) {
	proofs := strings.Contains(strings.ReplaceAll(d.doc.Path, "\\", "/"), "/proofs/")

	var imports []indentedBlock

	for _, block := range d.indentedBlocks() {
		first, _, _ := strings.Cut(d.doc.Text[d.lines[block.first]:], "\n")

		switch {
		case strings.HasPrefix(first, "from ") || strings.HasPrefix(first, "import "):
			imports = append(imports, block)
		case proofs && !strings.HasPrefix(first, "mod "):
			out.add(foldProof, block.first, block.last)
		default:
			out.add("", block.first, block.last)
		}
	}

	slices.SortFunc(imports, func(one, other indentedBlock) int {
		return cmp.Compare(one.first, other.first)
	})

	var found lineRuns
	for _, one := range imports {
		found = found.with(one.first, one.last)
	}

	found.addTo(out, foldImports)
}

// indentedBlocks is each line that says something, with the last line that is indented below it.
func (d *shaped) indentedBlocks() []indentedBlock {
	type opened struct{ indent, line int }

	var (
		open []opened
		out  []indentedBlock
	)

	last := 0
	closeFrom := func(indent int) {
		for len(open) > 0 && open[len(open)-1].indent >= indent {
			out = append(out, indentedBlock{first: open[len(open)-1].line, last: last})
			open = open[:len(open)-1]
		}
	}

	for line, start := range d.lines {
		text, _, _ := strings.Cut(d.doc.Text[start:], "\n")
		body := strings.TrimLeft(text, " \t")

		if strings.TrimSpace(body) == "" {
			continue
		}

		indent := len(text) - len(body)
		closeFrom(indent)

		open = append(open, opened{indent: indent, line: line})
		last = line
	}

	closeFrom(0)

	return out
}

type selectionRange struct {
	Parent *selectionRange `json:"parent,omitempty"`
	Range  Range           `json:"range"`
}

func selections(_ context.Context, doc *shaped, params *shapeParams) any {
	out := make([]*selectionRange, 0, len(params.Positions))

	for _, position := range params.Positions {
		out = append(out, doc.selection(doc.doc.Offset(position, doc.encoding)))
	}

	return out
}

// selection is the chain of ever wider spans around the offset.
func (d *shaped) selection(offset int) *selectionRange {
	found := d.spans()
	found = slices.DeleteFunc(found, func(one ide.Span) bool {
		return offset < one.Start || offset > one.End || one.Start >= one.End
	})
	found = append(found, ide.Span{Start: 0, End: len(d.doc.Text)})

	slices.SortStableFunc(found, func(one, other ide.Span) int {
		return cmp.Compare(other.End-other.Start, one.End-one.Start)
	})

	var out *selectionRange

	last := found[0]

	for _, one := range found {
		if out != nil && (one == last || one.Start < last.Start || one.End > last.End) {
			continue
		}

		out, last = &selectionRange{Parent: out, Range: d.rangeOf(one)}, one
	}

	return out
}

// spans is every part of the source that a selection may grow to.
func (d *shaped) spans() []ide.Span {
	var out []ide.Span

	for index, one := range d.lexemes {
		out = append(out, one.At)

		if closed, ok := d.match[index]; ok && closed > index {
			out = append(out,
				ide.Span{Start: one.At.End, End: d.lexemes[closed].At.Start},
				ide.Span{Start: one.At.Start, End: d.lexemes[closed].At.End})
		}
	}

	for index := range d.file.Items {
		item := &d.file.Items[index]
		out = append(out, item.Whole)

		for _, clause := range item.Clauses {
			out = append(out, clause.At)
		}
	}

	for _, start := range d.lines {
		line, _, _ := strings.Cut(d.doc.Text[start:], "\n")
		out = append(out, ide.Span{
			Start: start + len(line) - len(strings.TrimLeft(line, " \t")),
			End:   start + len(strings.TrimRight(line, " \t\r")),
		})
	}

	return out
}

type holesAnswer struct {
	Ranges []Range `json:"ranges"`
	Count  int     `json:"count"`
}

func holes(_ context.Context, doc *shaped, _ *shapeParams) any {
	out := make([]Range, 0, len(doc.file.Holes))
	for _, one := range doc.file.Holes {
		out = append(out, doc.rangeOf(one))
	}

	return holesAnswer{Ranges: out, Count: len(out)}
}
