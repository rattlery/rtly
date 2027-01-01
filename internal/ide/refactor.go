package ide

import (
	"cmp"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The groups a refactoring belongs to.
const (
	GroupExtract = "extract"
	GroupInline  = "inline"
	GroupRewrite = "rewrite"
	GroupMove    = "move"
)

const (
	indentStep  = "    "
	checkMe     = "// check me"
	unknown     = "_"
	unitText    = "()"
	todo        = "todo!()"
	anyOne      = "(_)"
	privateNote = "private"
	boolType    = "bool"
	charType    = "char"
	wordBreak   = "break"
	wordGoOn    = "continue"
	sizeType    = "usize"
	wordElse    = "else"
	wordErr     = "Err"
	wordLoop    = "loop"
	wordNone    = "None"
	wordReturn  = "return"
	wordWhile   = "while"
	assigning   = 1
	ranging     = 2
	casting     = 12
	prefixed    = 13
	postfix     = 14
	atom        = 100
	beyond      = 2
	maxTargets  = 8
	maxTyping   = 12
)

// Refactoring is one change offered at a place. Notes say what its user still has to check.
type Refactoring struct {
	Title, Group string
	Edits        []Rewrite
	Notes        []string
}

// Refactorings are the changes that fit the selection of a Rattle file of the project.
func (s *Snapshot) Refactorings(file string, selected Span) []Refactoring {
	from := s.files[key(file)]
	if from == nil || from.pkg != "" || from.parsed().Lang != Rattle ||
		selected.Start < 0 || selected.End > len(from.text) || selected.Start > selected.End {
		return nil
	}

	work := &refactor{
		of:    s,
		from:  from,
		facts: s.facts(from),
		at:    trimmed(from.text, selected),
		out:   nil,
	}
	work.extract()
	work.inline()
	work.signature()
	work.arms()
	work.methods()
	work.move()

	return work.out
}

type refactor struct {
	*facts

	of   *Snapshot
	from *source
	out  []Refactoring
	at   Span
}

type stretch struct{ first, last int }

type spelled struct {
	text  string
	width int
}

type located struct {
	text string
	at   int
}

type looseness struct{ bound, split int }

type sides struct{ left, right int }

type header struct{ name, result string }

func (r *refactor) offer(title, group string, edits []Rewrite, notes ...string) {
	if len(edits) > 0 {
		r.out = append(r.out, Refactoring{Title: title, Group: group, Edits: edits, Notes: notes})
	}
}

func change(from *source, start, end int, text string) Rewrite {
	return Rewrite{File: from.path, At: Span{Start: start, End: end}, Text: text, Why: ""}
}

func trimmed(text string, span Span) Span {
	for span.Start < span.End && strings.IndexByte(" \t\r\n", text[span.Start]) >= 0 {
		span.Start++
	}

	for span.End > span.Start && strings.IndexByte(" \t\r\n", text[span.End-1]) >= 0 {
		span.End--
	}

	return span
}

// selection is the places of the first and last lexeme of a selection that cuts none.
func (r *refactor) selection() (stretch, bool) {
	first := r.facts.at(r.at.Start)
	last := r.facts.at(r.at.End) - 1
	none := stretch{first: 0, last: 0}

	if r.at.Start == r.at.End || first > last || r.start(first) != r.at.Start ||
		r.stop(last) != r.at.End {
		return none, false
	}

	depth := 0

	for pos := first; pos <= last; pos++ {
		switch r.is(pos) {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		default:
		}

		if depth < 0 {
			return none, false
		}
	}

	return stretch{first: first, last: last}, depth == 0
}

func compound() []string {
	return []string{
		"..=", "<<=", ">>=", "==", "!=", "<=", ">=", "&&", "||", "<<", ">>", "..",
		"+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=",
	}
}

// operator is the sign that starts at pos and how many lexemes it takes.
func (r *refactor) operator(pos int) spelled {
	for _, text := range compound() {
		width := len(text)
		if pos+width <= len(r.all) && r.stop(pos+width-1)-r.start(pos) == width &&
			r.text[r.start(pos):r.stop(pos+width-1)] == text {
			return spelled{text: text, width: width}
		}
	}

	return spelled{text: r.is(pos), width: 1}
}

// operatorBefore is the sign that ends just before pos, and where it starts.
func (r *refactor) operatorBefore(pos int) located {
	for width := len("..="); width > 1; width-- {
		if found := r.operator(pos - width); pos >= width && found.width == width {
			return located{text: found.text, at: pos - width}
		}
	}

	return located{text: r.is(pos - 1), at: pos - 1}
}

func precedence(text string) int {
	levels := [...][]string{
		{"=", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<=", ">>="},
		{"..", "..="},
		{"||"},
		{"&&"},
		{"==", "!=", "<", ">", "<=", ">="},
		{"|"},
		{"^"},
		{"&"},
		{"<<", ">>"},
		{"+", "-"},
		{"*", "/", "%"},
		{"as"},
	}

	for index, level := range levels {
		if slices.Contains(level, text) {
			return index + assigning
		}
	}

	return 0
}

func (r *refactor) unaryAt(pos int) bool {
	if !slices.Contains([]string{"-", "!", "*", "&"}, r.is(pos)) {
		return false
	}

	before := r.operatorBefore(pos).text

	return pos == 0 || precedence(before) > 0 && before != ">" ||
		slices.Contains(
			[]string{"(", "[", "{", ",", ";", "=>", wordReturn, "in", "if", kwMatch, wordWhile},
			before,
		)
}

// loosest is how tightly the weakest operator of an expression binds, the operator, and where it
// is. It is false for what is no expression.
func (r *refactor) loosest(first, last int) (looseness, bool) {
	none := looseness{bound: 0, split: 0}
	if r.noExpression(first, last) {
		return none, false
	}

	out := looseness{bound: atom, split: -1}

	for pos := first; pos <= last; {
		next, ok := r.weigh(pos, last, &out)
		if !ok {
			return none, false
		}

		pos = next
	}

	return out, precedence(r.is(last)) == 0
}

func (r *refactor) noExpression(first, last int) bool {
	if slices.Contains(
		[]string{kwLet, wordReturn, wordBreak, wordGoOn, ".", "?", ":", "->"},
		r.is(first),
	) {
		return true
	}

	return r.isWord(last) && slices.Contains([]string{"(", "::", "!"}, r.is(last+1)) &&
		r.is(last+beyond) != "=" ||
		r.adjoined(first, last)
}

func (r *refactor) weigh(pos, last int, out *looseness) (int, bool) {
	found := r.operator(pos)

	switch found.text {
	case ";", ",", "=>", ":", "->":
		return pos, false
	case "(", "[", "{":
		return r.after(pos), true
	case "::":
		if r.is(pos+1) == "<" {
			return r.findTyped(pos+beyond, last+1, ">") + 1, true
		}
	default:
	}

	bound := precedence(found.text)
	if r.unaryAt(pos) {
		bound = prefixed
	}

	if bound > 0 && bound <= out.bound {
		*out = looseness{bound: bound, split: pos}
	}

	return pos + found.width, true
}

func (r *refactor) boundOf(first, last int) int {
	if found, ok := r.loosest(first, last); ok {
		return found.bound
	}

	return atom
}

// adjoined tells whether two words or a block and a word stand side by side, which no single
// expression does.
func (r *refactor) adjoined(first, last int) bool {
	joins := []string{
		"as",
		wordElse,
		"if",
		kwMatch,
		kwMut,
		kwMove,
		kwUnsafe,
		kwLet,
		"in",
		wordReturn,
		wordBreak,
	}

	for pos := first; pos < last; pos++ {
		next := r.is(pos + 1)
		if !r.isWord(pos+1) || r.is(pos) != "}" && slices.Contains(joins, next) {
			continue
		}

		if r.is(pos) == "}" && next != wordElse && next != "as" ||
			r.isWord(pos) && !slices.Contains(joins, r.is(pos)) {
			return true
		}
	}

	return false
}

// around is how tightly what stands beside an expression holds it, and false where no
// expression can stand.
func (r *refactor) around(first, last int) (sides, bool) {
	none := sides{left: 0, right: 0}

	left, before := r.holdBefore(first)
	if !before {
		return none, false
	}

	right, after := r.holdAfter(last)
	if !after {
		return none, false
	}

	return sides{left: left, right: right}, true
}

func (r *refactor) holdBefore(first int) (int, bool) {
	before := r.operatorBefore(first)
	left := precedence(before.text)

	switch {
	case first > 0 && r.unaryAt(before.at):
		return prefixed, true
	case slices.Contains(
		[]string{"(", "[", "{", ",", ";", "=>", wordReturn, "in", "if", kwMatch, wordWhile, ""},
		before.text,
	):
		return 0, true
	case before.text == ":" && r.literalBrace(r.openOf(first)):
		return 0, true
	default:
		return left, left != 0
	}
}

func (r *refactor) holdAfter(last int) (int, bool) {
	after := r.operator(last + 1).text
	right := precedence(after)

	switch {
	case slices.Contains([]string{".", "(", "[", "?"}, after):
		return postfix, true
	case slices.Contains([]string{")", "]", "}", ",", ";", "{", "=>", ""}, after):
		return 0, true
	default:
		return right, right > assigning
	}
}

// literalBrace tells a brace of a struct literal from a block.
func (r *refactor) literalBrace(open int) bool {
	name := r.is(open - 1)
	first, _ := utf8.DecodeRuneInString(name)

	if !unicode.IsUpper(first) || r.is(open-beyond) == "->" {
		return false
	}

	closed := min(r.pair[open], len(r.all))

	return r.find(open+1, closed, ";") == closed && r.is(open+1) != kwLet &&
		slices.Contains([]string{":", ",", "}"}, r.is(open+beyond))
}

// wrapped is the text of an expression where it takes the place of the lexemes first to last.
func (r *refactor) wrapped(text string, bound, first, last int) string {
	before := r.operatorBefore(first)
	left := precedence(before.text)

	if first > 0 && r.unaryAt(before.at) {
		left = prefixed
	}

	after := r.operator(last + 1).text
	right := precedence(after)

	if slices.Contains([]string{".", "(", "[", "?"}, after) {
		right = postfix
	}

	if bound < atom && (left >= bound || right > bound) || left == prefixed && bound < prefixed {
		return "(" + text + ")"
	}

	return text
}

// body is the function that holds the offset in its braces.
func (r *refactor) body(offset int) *Item {
	var out *Item

	for index := range r.file.Items {
		item := &r.file.Items[index]
		if item.Kind == Func && item.Body.Start < offset && offset < item.Body.End &&
			(out == nil || item.Body.Start > out.Body.Start) {
			out = item
		}
	}

	return out
}

func (r *refactor) holder(kind Kind, offset int) *Item {
	for index := range r.file.Items {
		item := &r.file.Items[index]
		if item.Kind == kind && item.Body.Start < offset && offset < item.Body.End {
			return item
		}
	}

	return nil
}

// blockBrace tells whether statements can stand directly in the braces that open at pos.
func (r *refactor) blockBrace(open int, body *Item) bool {
	if r.start(open) == body.Body.Start {
		return true
	}

	if r.literalBrace(open) {
		return false
	}

	closed := min(r.pair[open], len(r.all))
	if r.is(open+1) == kwLet || r.find(open+1, closed, ";") < closed ||
		slices.Contains([]string{wordElse, wordLoop, kwUnsafe, "=>", "="}, r.is(open-1)) {
		return true
	}

	for pos := open - 1; pos >= 0; pos-- {
		switch r.is(pos) {
		case "if", wordWhile, kwFor:
			return true
		case kwMatch, ";", "{", "}":
			return false
		default:
		}
	}

	return false
}

// statement is the place where the statement that holds pos starts, in the nearest block.
func (r *refactor) statement(pos int, body *Item) int {
	for back := pos - 1; back >= 0; back-- {
		switch r.is(back) {
		case ";":
			return back + 1
		case "}":
			if r.endsStatement(back) {
				return back + 1
			}

			back = min(r.pair[back], back)
		case ")", "]":
			back = min(r.pair[back], back)
		case "{":
			if r.blockBrace(back, body) {
				return back + 1
			}
		default:
		}
	}

	return 0
}

func (r *refactor) endsStatement(closing int) bool {
	newline := strings.Contains(r.text[r.stop(closing):r.start(closing+1)], "\n")

	return newline &&
		(r.isWord(closing+1) && r.is(closing+1) != wordElse || r.is(closing+1) == "*")
}

// lineStart is the start of the line of the offset, and indent the blanks it begins with.
func lineStart(
	text string,
	offset int,
) int {
	return strings.LastIndexByte(text[:offset], '\n') + 1
}

func indentAt(text string, offset int) string {
	line := text[lineStart(text, offset):]

	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}

// reindent moves the lines after the first from one indent to another. Lines inside a string stay.
func reindent(text, from, indent string) string {
	var inside []Span

	for _, one := range lex(text) {
		if one.class == literal {
			inside = append(inside, Span{Start: one.start, End: one.end})
		}
	}

	var out []byte

	offset := 0

	for index, line := range strings.SplitAfter(text, "\n") {
		rest, cut := strings.CutPrefix(line, from)
		if index > 0 && cut && !within(inside, offset) && strings.TrimSpace(line) != "" {
			out = append(out, indent+rest...)
		} else {
			out = append(out, line...)
		}

		offset += len(line)
	}

	return string(out)
}

// fresh is a name that no word of the file has.
func (r *refactor) fresh(base string) string {
	name := base

	for next := 2; slices.ContainsFunc(r.sites, func(one site) bool { return one.name() == name }); next++ {
		name = base + strconv.Itoa(next)
	}

	return name
}

func primitives() []string {
	return strings.Fields(
		"u8 u16 u32 u64 u128 usize i8 i16 i32 i64 i128 isize bool char f32 f64",
	)
}

// typeOf is the type of the expression between the two places as it is written, or empty.
func (r *refactor) typeOf(first, last, depth int) string {
	if depth > maxTyping || !r.ordered(first, last) {
		return ""
	}

	if first == last {
		return r.typeOfWord(first, depth)
	}

	found, ok := r.loosest(first, last)

	switch {
	case !ok:
		return ""
	case r.is(first) == "(" && r.pair[first] == last:
		return r.typeOf(first+1, last-1, depth+1)
	default:
		return r.typeOfOperation(stretch{first: first, last: last}, found, depth)
	}
}

func (r *refactor) ordered(first, last int) bool {
	return first <= last && first >= 0 && last < len(r.all)
}

func (r *refactor) typeOfOperation(span stretch, found looseness, depth int) string {
	bound, split := found.bound, found.split

	switch {
	case bound == prefixed && r.is(split) == "!":
		return r.typeOf(split+1, span.last, depth+1)
	case bound == casting && r.is(split) == "as":
		return r.text[r.start(split+1):r.stop(span.last)]
	case bound >= precedence("||") && bound <= precedence("<"):
		return boolType
	case bound < atom && bound >= precedence("|"):
		return r.typeOfSides(span, split, depth)
	default:
		return r.typeOfCall(span.first, span.last, depth)
	}
}

func (r *refactor) typeOfSides(span stretch, split, depth int) string {
	width := r.operator(split).width

	return cmp.Or(
		r.typeOf(span.first, split-1, depth+1),
		r.typeOf(split+width, span.last, depth+1),
	)
}

func (r *refactor) typeOfWord(pos, depth int) string {
	text := r.text[r.start(pos):r.stop(pos)]

	if written, ok := writtenLiteral(text); ok {
		return written
	}

	if index := r.local(text, r.start(pos)); index >= 0 {
		return r.typeOfBinding(index, depth+1)
	}

	return r.typeOfConst(text, r.start(pos))
}

func writtenLiteral(text string) (string, bool) {
	switch {
	case text == kwTrue || text == kwFalse:
		return boolType, true
	case strings.HasPrefix(text, "\""):
		return "&str", true
	case strings.HasPrefix(text, "'"):
		return charType, true
	case strings.HasPrefix(text, "b'"):
		return "u8", true
	case text[0] >= '0' && text[0] <= '9':
		return suffixType(text), true
	default:
		return "", false
	}
}

func suffixType(number string) string {
	for _, suffix := range primitives() {
		if strings.HasSuffix(number, suffix) {
			return suffix
		}
	}

	return ""
}

func (r *refactor) typeOfConst(name string, offset int) string {
	found := r.of.At(r.from.path, offset)
	if len(found) != 1 || found[0].Item.Kind != Const || found[0].Item.Name != name {
		return ""
	}

	_, rest, ok := strings.Cut(found[0].Item.Signature, ":")
	if !ok {
		return ""
	}

	written, _, _ := strings.Cut(rest, "=")

	return strings.TrimSuffix(strings.TrimSpace(written), ";")
}

func (r *refactor) typeOfBinding(index, depth int) string {
	one := &r.binds[index]

	switch {
	case len(one.steps) > 0 || depth > maxTyping:
	case one.mode == annotated && one.last > one.first:
		return r.text[r.start(one.first):r.stop(one.last-1)]
	case one.mode == assigned && r.is(one.first-1) == "=":
		return r.typeOf(one.first, one.last-1, depth+1)
	default:
	}

	return ""
}

func (r *refactor) typeOfCall(first, last, depth int) string {
	if r.is(last) == "}" {
		return r.typeOfLiteral(first, last)
	}

	if r.is(last) != ")" {
		return ""
	}

	name := r.openOf(last) - 1

	switch {
	case !r.isWord(name):
		return ""
	case r.is(name) == "len" && r.is(name-1) == ".":
		return sizeType
	case r.keepsType(name):
		return r.typeOf(first, name-beyond, depth+1)
	default:
		return r.resultOf(name)
	}
}

func (r *refactor) typeOfLiteral(first, last int) string {
	open := r.openOf(last)
	if r.literalBrace(open) && r.isWord(first) && first == open-1 {
		return r.is(first)
	}

	return ""
}

func (r *refactor) keepsType(method int) bool {
	return r.is(method-1) == "." && (strings.HasPrefix(r.is(method), "saturating_") ||
		strings.HasPrefix(r.is(method), "wrapping_"))
}

func (r *refactor) resultOf(name int) string {
	found := r.of.At(r.from.path, r.start(name))
	if len(found) != 1 || found[0].Item.Kind != Func {
		return ""
	}

	result := signatureOf(found[0].Item.Signature).result
	if result != "" && strings.Contains(result, selfType) {
		result = strings.ReplaceAll(result, selfType, found[0].Item.Container)
	}

	return result
}

// signatureOf splits the written head of a function into its name with parameters and its result.
func signatureOf(signature string) header {
	depth := 0

	for _, one := range lex(signature) {
		switch signature[one.start:one.end] {
		case "(":
			depth++
		case ")":
			depth--
		case "->":
			if depth == 0 {
				result, _, _ := strings.Cut(signature[one.end:], " where ")

				return header{
					name:   signature[:one.start],
					result: strings.TrimSuffix(strings.TrimSpace(result), ";"),
				}
			}
		default:
		}
	}

	return header{name: signature, result: ""}
}

// addUse is the edit that names a path at the top of a file, and removeUse is its opposite.
func addUse(from *source, name string) Rewrite {
	line := "use " + name + ";\n"

	for _, use := range slices.Backward(from.parsed().Uses) {
		if !use.InContract && indentAt(from.text, use.At.Start) == "" {
			end := strings.IndexByte(from.text[use.At.Start:], '\n')
			if end >= 0 {
				below := use.At.Start + end + 1

				return change(from, below, below, line)
			}
		}
	}

	top := headEnd(from.text)

	return change(from, top, top, line+"\n")
}

// removeUse takes the line of a use of one name away, with the blank line that only it needed.
func removeUse(from *source, offset int) (Rewrite, bool) {
	start := lineStart(from.text, offset)
	end := strings.IndexByte(from.text[offset:], '\n')

	if end < 0 || !strings.HasPrefix(from.text[start:], "use ") ||
		strings.ContainsAny(from.text[start:offset+end], "{*") {
		var none Rewrite

		return none, false
	}

	end += offset + 1
	alone := !strings.HasPrefix(from.text[:start], "use ") &&
		!strings.Contains(from.text[:start], "\nuse ")

	if alone && !strings.HasPrefix(from.text[end:], "use ") &&
		strings.HasPrefix(from.text[end:], "\n") {
		end++
	}

	return change(from, start, end, ""), true
}

func isRattle(name string) bool { return path.Ext(name) == ".rt" }

func (r *refactor) extract() {
	selected, ok := r.selection()
	if !ok {
		return
	}

	body := r.body(r.at.Start)
	if body == nil {
		return
	}

	first, last := selected.first, selected.last
	start := r.statement(first, body)

	if r.pattern(first, last) {
		return
	}

	if r.expression(first, last) && r.hoists(start, first, last) {
		r.variable(start)
		r.constant(first, last)
	}

	r.function(body, start, first, last)
}

// enclosing is the place of the bracket that is open around the lexeme, or -1.
func (r *refactor) enclosing(pos int) int {
	for back := pos - 1; back >= 0; back-- {
		switch r.is(back) {
		case ")", "]", "}":
			back = r.openOf(back)
		case "(", "[", "{":
			return back
		default:
		}
	}

	return -1
}

// pattern tells whether the lexemes stand in a pattern or a guard, where nothing can be taken out.
func (r *refactor) pattern(first, last int) bool {
	level := r.enclosing(first)
	for level >= 0 && r.is(level) != "{" {
		last = r.pair[level]
		level = r.enclosing(level)
	}

	return r.armFollows(last+1) || r.letHolds(first, last)
}

func (r *refactor) armFollows(from int) bool {
	for pos := from; pos < len(r.all); {
		switch found := r.operator(pos); found.text {
		case "=>":
			return true
		case ",", ";", "}", "{":
			return false
		case "(", "[":
			pos = r.after(pos)
		default:
			pos += found.width
		}
	}

	return false
}

func (r *refactor) letHolds(first, last int) bool {
	for pos := first - 1; pos >= 0; pos-- {
		switch r.is(pos) {
		case kwLet:
			equals := r.findTyped(pos+1, len(r.all), "=", ";")

			return last < equals
		case ";", "{", "}":
			return false
		default:
		}
	}

	return false
}

// expression tells whether the lexemes are one whole expression where they stand.
func (r *refactor) expression(first, last int) bool {
	found, exists := r.loosest(first, last)
	if !exists {
		return false
	}

	held, placed := r.around(first, last)
	if !placed || held.left >= found.bound || held.right > found.bound {
		return false
	}

	if first != last || !r.isWord(first) {
		return true
	}

	one := r.site(r.start(first))

	return one == nil && (r.is(first) == kwTrue || r.is(first) == kwFalse)
}

// hoists tells whether an expression can be worked out ahead of its statement.
func (r *refactor) hoists(start, first, last int) bool {
	for pos := start; pos < first; pos++ {
		if slices.Contains(
			[]string{"=>", "&&", "||", "|", wordWhile, wordElse},
			r.operator(pos).text,
		) {
			return false
		}
	}

	whole := start == first && (r.is(last+1) == ";" || r.is(last+1) == "")

	return !whole && r.start(start) <= r.start(first) && r.boundBefore(first, last, r.start(start))
}

func (s *site) among(first, last int) bool { return s.tok >= first && s.tok <= last }

// boundBefore tells whether every local of the lexemes is known at the offset.
func (r *refactor) boundBefore(first, last, offset int) bool {
	for _, one := range r.sites {
		if one.bind >= 0 && one.among(first, last) {
			held := &r.binds[one.bind]
			if held.from > offset && held.at.Start < r.start(first) {
				return false
			}
		}
	}

	return true
}

// before puts a line in front of the text at the offset.
func (r *refactor) before(offset int, line string) Rewrite {
	indent := indentAt(r.text, offset)
	if lineStart(r.text, offset)+len(indent) == offset {
		return change(r.from, offset, offset, line+"\n"+indent)
	}

	return change(r.from, offset, offset, line+" ")
}

func (r *refactor) variable(start int) {
	name := r.fresh("value")

	r.offer("Extract variable", GroupExtract, []Rewrite{
		r.before(r.start(start), "let "+name+" = "+r.text[r.at.Start:r.at.End]+";"),
		change(r.from, r.at.Start, r.at.End, name),
	})
}

// fixed tells whether the lexemes are worked out from literals and constants alone.
func (r *refactor) fixed(first, last int) bool {
	for pos := first; pos <= last; pos++ {
		word := r.is(pos)

		switch {
		case !r.isWord(pos), word == kwTrue, word == kwFalse, word == "as", r.is(pos-1) == "as":
		case strings.ToUpper(word) != word:
			return false
		case r.typeOfConst(word, r.start(pos)) == "":
			return false
		default:
		}
	}

	return true
}

func (r *refactor) constant(first, last int) {
	if !r.fixed(first, last) {
		return
	}

	written := r.typeOf(first, last, 0)
	if r.operatorBefore(first).text == "=" {
		start := r.statement(first, r.body(r.at.Start))
		if colon := r.find(start, first, ":"); r.is(start) == kwLet && colon < first {
			written = r.text[r.start(colon+1):r.stop(first-beyond)]
		}
	}

	var notes []string

	title := "Extract constant"
	if written == "" {
		written, title = unknown, "Extract constant (write its type for the _)"
		notes = []string{"write the type of the constant in place of _"}
	}

	top := r.at.Start

	for index := range r.file.Items {
		whole := r.file.Items[index].Whole
		if whole.Start < top && r.at.Start < whole.End {
			top = whole.Start
		}
	}

	top = lineStart(r.text, documented(r.text, top))
	name := r.fresh("VALUE")

	r.offer(title, GroupExtract, []Rewrite{
		change(r.from, top, top,
			"const "+name+": "+written+" = "+r.text[r.at.Start:r.at.End]+";\n\n"),
		change(r.from, r.at.Start, r.at.End, name),
	}, notes...)
}

// statements tells whether the lexemes are whole statements of one block.
func (r *refactor) statements(start, first, last int) bool {
	if start != first {
		return false
	}

	next := r.is(last + 1)

	switch r.is(last) {
	case ";":
		return true
	case "}":
		return next != wordElse && next != "." && next != ";"
	default:
		return next == "}"
	}
}

// local is a local that the extracted lines take, and how.
type local struct {
	name, written, pass string
	bind                int
	assigned, used      bool
}

// extraction is the function that some lines become.
type extraction struct {
	result       string
	name         string
	method       string
	params, outs []local
	value        bool
	ends         bool
}

func (r *refactor) function(body *Item, start, first, last int) {
	whole := r.statements(start, first, last)
	if !whole && !r.expression(first, last) || r.holder(Trait, r.at.Start) != nil ||
		r.leaves(first, last) {
		return
	}

	made := &extraction{
		params: nil, outs: nil, result: "", name: r.fresh("extracted"), method: "",
		value: !whole, ends: r.is(last) == ";",
	}

	r.settleResult(made, body, stretch{first: first, last: last})
	r.takes(made, first, last)

	if !r.gives(made, first, last) {
		return
	}

	r.written(body, made, first, last)
}

func (r *refactor) settleResult(made *extraction, body *Item, span stretch) {
	whole := !made.value
	open := r.place(body.Body.Start)
	closed := min(r.pair[open], len(r.all))
	last := span.last

	if whole && r.closesBlock(last) {
		declared := signatureOf(body.Signature).result
		made.value = r.is(last) != "}" || last+1 == closed && declared != ""
	}

	switch {
	case !made.value:
	case whole && last+1 == closed:
		made.result = signatureOf(body.Signature).result
	case whole:
		made.result = cmp.Or(r.typeOf(r.statement(last+1, body), last, 0), unknown)
	default:
		made.result = cmp.Or(r.typeOf(span.first, last, 0), unknown)
	}
}

func (r *refactor) leaves(first, last int) bool {
	for pos := first; pos <= last; pos++ {
		if slices.Contains([]string{wordReturn, "?", wordBreak, wordGoOn, kwAwait}, r.is(pos)) {
			return true
		}
	}

	return false
}

// takes finds the locals that the lexemes read from around them.
func (r *refactor) takes(made *extraction, first, last int) {
	for index := range r.sites {
		one := &r.sites[index]
		if !r.readFromAround(one, first, last) {
			continue
		}

		place := r.parameterOf(made, one.bind)
		if precedence(r.operator(one.tok+1).text) == assigning {
			made.params[place].assigned = true
		}
	}

	for place := range made.params {
		r.passing(&made.params[place], first, last)
	}
}

func (r *refactor) readFromAround(one *site, first, last int) bool {
	if one.bind < 0 || !one.among(first, last) {
		return false
	}

	held := &r.binds[one.bind]

	return held.mode != generic && held.mode != ownSelf && held.at.Start < r.start(first)
}

func (r *refactor) parameterOf(made *extraction, bind int) int {
	place := slices.IndexFunc(made.params, func(one local) bool { return one.bind == bind })
	if place >= 0 {
		return place
	}

	name := r.binds[bind].name
	made.params = append(made.params, local{
		name: name, written: cmp.Or(r.typeOfBinding(bind, 0), unknown), pass: name, bind: bind,
		assigned: false, used: false,
	})

	return len(made.params) - 1
}

func (r *refactor) mutable(index int) bool {
	return r.is(r.place(r.binds[index].at.Start)-1) == kwMut
}

// usedAfter tells whether the binding is named behind the lexeme.
func (r *refactor) usedAfter(index, last int) bool {
	return slices.ContainsFunc(
		r.sites,
		func(one site) bool { return one.bind == index && one.tok > last },
	)
}

// passing settles how a local is handed over: by value, as a value that is changed, or lent.
func (r *refactor) passing(one *local, first, last int) {
	one.used = r.usedAfter(one.bind, last)
	if !r.mutable(one.bind) || one.assigned || !one.used || strings.HasPrefix(one.written, "&") {
		return
	}

	changes := slices.ContainsFunc(r.sites, func(held site) bool {
		return held.bind == one.bind && held.among(first, last) &&
			(r.is(held.tok+1) == "." || r.is(held.tok+1) == "[")
	})
	if changes && !slices.Contains(primitives(), one.written) {
		one.written, one.pass = "&mut "+one.written, "&mut "+one.name
	}
}

// gives finds what the code behind the lines still needs from them.
func (r *refactor) gives(made *extraction, first, last int) bool {
	declared := r.declaredInside(made, first, last)
	assigned := 0

	for _, one := range made.params {
		if one.assigned && one.used {
			made.outs = append(made.outs, one)
			assigned++
		}
	}

	return (declared == 0 || assigned == 0) && (!made.value || len(made.outs) == 0)
}

func (r *refactor) declaredInside(made *extraction, first, last int) int {
	declared := 0

	for index := range r.binds {
		held := &r.binds[index]
		if held.at.Start < r.start(first) || held.at.Start >= r.stop(last) ||
			!r.usedAfter(index, last) {
			continue
		}

		made.outs = append(made.outs, local{
			name: held.name, written: cmp.Or(r.typeOfBinding(index, 0), unknown), pass: "",
			bind: index, assigned: false, used: true,
		})
		declared++
	}

	return declared
}

// receiver is how the function writes self, and what a call writes before the name.
func (r *refactor) receiver(body *Item, made *extraction, first, last int) string {
	if r.holder(Impl, r.at.Start) == nil {
		return ""
	}

	made.method = "Self::"

	for pos := first; pos <= last; pos++ {
		if r.is(pos) != kwSelf {
			continue
		}

		made.method = "self."
		open := r.find(r.place(body.At.Start), len(r.all), "(")
		end := r.find(open+1, r.pair[open], ",")

		return r.text[r.start(open+1):r.stop(end-1)]
	}

	return ""
}

func tupled(items []string) string {
	if len(items) == 1 {
		return items[0]
	}

	return "(" + strings.Join(items, ", ") + ")"
}

// call is what stands where the lines stood.
func (r *refactor) call(made *extraction) string {
	args := make([]string, 0, len(made.params))
	for _, one := range made.params {
		args = append(args, one.pass)
	}

	call := made.method + made.name + "(" + strings.Join(args, ", ") + ")"

	if len(made.outs) == 0 {
		if made.ends {
			return call + ";"
		}

		return call
	}

	names := make([]string, 0, len(made.outs))
	fresh := made.outs[0].pass == ""

	for _, one := range made.outs {
		name := one.name
		if fresh && r.mutable(one.bind) {
			name = "mut " + name
		}

		names = append(names, name)
	}

	if fresh {
		return "let " + tupled(names) + " = " + call + ";"
	}

	return tupled(names) + " = " + call + ";"
}

type clauses struct{ given, told []string }

// conditions splits the conditions of the function the lines came from into those that the new
// one can be given and those that stay as words.
func (r *refactor) conditions(body *Item, made *extraction) clauses {
	out := clauses{given: nil, told: nil}

	for _, clause := range body.Clauses {
		held := clause.Kind == wordNeeds

		for _, one := range r.sites {
			if one.bind >= 0 && one.at.Start >= clause.At.Start && one.at.Start < clause.At.End &&
				!slices.ContainsFunc(
					made.params,
					func(taken local) bool { return taken.bind == one.bind },
				) {
				held = false
			}
		}

		text := r.text[clause.At.Start:clause.At.End]
		if held {
			out.given = append(out.given, text)
		} else {
			out.told = append(out.told, strings.Split(text, "\n")...)
		}
	}

	return out
}

// generics is the type parameters of the function that the new one needs too.
func closingAngle(head string, open int) int {
	closed := open

	for depth := 0; closed < len(head); closed++ {
		if head[closed] == '<' {
			depth++
		}

		if head[closed] == '>' {
			depth--
		}

		if depth == 0 {
			break
		}
	}

	return closed
}

func generics(body *Item, made *extraction) string {
	head := signatureOf(body.Signature).name
	open := strings.Index(head, "<")

	if open < 0 || open > strings.Index(head, "(") {
		return ""
	}

	closed := closingAngle(head, open)
	named := head[open:min(closed+1, len(head))]
	written := []string{made.result}

	for _, one := range made.params {
		written = append(written, one.written)
	}

	types := strings.Join(written, " ")

	for _, one := range lex(types) {
		if one.class == word && slices.ContainsFunc(lex(named), func(held lexeme) bool {
			return named[held.start:held.end] == types[one.start:one.end]
		}) {
			return named
		}
	}

	return ""
}

func (e *extraction) parameterList(self string) []string {
	params := make([]string, 0, len(e.params)+1)

	if self != "" {
		params = append(params, self)
	}

	for _, one := range e.params {
		name := one.name
		if one.assigned {
			name = "mut " + name
		}

		params = append(params, name+": "+one.written)
	}

	return params
}

func (r *refactor) written(body *Item, made *extraction, first, last int) {
	params := made.parameterList(r.receiver(body, made, first, last))
	results, values := make([]string, 0, len(made.outs)), make([]string, 0, len(made.outs))

	for _, one := range made.outs {
		results, values = append(results, one.written), append(values, one.name)
	}

	if len(results) > 0 {
		made.result = tupled(results)
	}

	head := "fn " + made.name + generics(body, made) + "(" + strings.Join(params, ", ") + ")"
	if made.result != "" && made.result != unitText {
		head += " -> " + made.result
	}

	inner := indentAt(r.text, body.Whole.Start) + indentStep
	moved := reindent(r.text[r.start(first):r.stop(last)], indentAt(r.text, r.start(first)), inner)

	if len(values) > 0 {
		moved += "\n" + inner + tupled(values)
	}

	title, notes := "Extract function", []string(nil)
	if strings.Contains(head, ": "+unknown) || strings.HasSuffix(head, "-> "+unknown) ||
		strings.Contains(made.result, unknown) {
		title = "Extract function (write the types for the _)"
		notes = []string{"write the types that rtly could not tell in place of _"}
	}

	r.offer(title, GroupExtract, []Rewrite{
		change(r.from, r.start(first), r.stop(last), r.call(made)),
		change(r.from, body.Whole.End, body.Whole.End, r.definition(body, made, head, moved)),
	}, notes...)
}

func (r *refactor) definition(body *Item, made *extraction, head, moved string) string {
	indent := indentAt(r.text, body.Whole.Start)
	inner := indent + indentStep
	out := []byte("\n\n")

	held := r.conditions(body, made)
	if len(held.given)+len(held.told) > 0 {
		out = append(out, indent+checkMe+": conditions of "+body.Name+"\n"...)
	}

	for _, line := range held.told {
		out = append(out, indent+"// "+strings.TrimSpace(line)+"\n"...)
	}

	out = append(out, indent+head...)

	for _, clause := range held.given {
		out = append(out, "\n"+inner+clause...)
	}

	if len(held.given) > 0 {
		out = append(out, "\n"+indent+"{"...)
	} else {
		out = append(out, " {"...)
	}

	return string(append(out, "\n"+inner+moved+"\n"+indent+"}"...))
}

// reading is the places of another file, as the refactoring sees its own.
func (r *refactor) reading(name string) *refactor {
	from := r.of.files[key(name)]
	if from == nil || from.pkg != "" || !isRattle(from.path) {
		return nil
	}

	return &refactor{
		of:    r.of,
		from:  from,
		facts: r.of.facts(from),
		out:   nil,
		at:    Span{Start: 0, End: 0},
	}
}

// target is the one declaration of the project that the cursor names.
func (r *refactor) target(kinds ...Kind) (Target, bool) {
	found := r.of.At(r.from.path, r.at.Start)
	if len(found) != 1 || !found[0].Local || !slices.Contains(kinds, found[0].Item.Kind) {
		var none Target

		return none, false
	}

	return found[0], true
}

func (r *refactor) useAt(offset int) (Use, bool) {
	for _, use := range r.file.Uses {
		if use.At.Start == offset {
			return use, true
		}
	}

	var none Use

	return none, false
}

func (r *refactor) inline() {
	if r.inlineLocal() {
		return
	}

	if found, ok := r.target(Const); ok {
		r.inlineConst(&found)
	}

	if found, ok := r.target(Func); ok {
		r.inlineFunction(&found)
	}
}

// bindingAt is the local that the cursor names or declares, or -1.
func (r *refactor) bindingAt() int {
	for index := range r.binds {
		if held := r.binds[index].at; held.Start <= r.at.Start && r.at.Start <= held.End {
			return index
		}
	}

	if one := r.site(r.at.Start); one != nil {
		return one.bind
	}

	return -1
}

func (r *refactor) inlineLocal() bool {
	index := r.bindingAt()
	if index < 0 {
		return false
	}

	r.inlineBinding(index)

	return true
}

func (r *refactor) inlineBinding(index int) {
	held := &r.binds[index]
	name := r.place(held.at.Start)

	let, ok := r.letValue(held, name)
	if !ok {
		return
	}

	equals, semi := let.equals, let.semi

	uses := r.usesOf(index, name)
	if len(uses) == 0 || !r.unchanged(equals+1, semi-1, uses) {
		return
	}

	bound := r.boundOf(equals+1, semi-1)
	value := r.text[r.start(equals+1):r.stop(semi-1)]
	removed := r.letSpan(name, semi)
	edits := append(
		[]Rewrite{change(r.from, removed.Start, removed.End, "")},
		r.replaced(held.name, value, bound, uses)...,
	)

	var notes []string

	title := "Inline variable `" + held.name + "`"
	if len(uses) > 1 && (strings.Contains(value, "(") || strings.Contains(value, "?")) {
		title += " (its value is then worked out at every use)"
		notes = []string{"the value is now worked out at every use"}
	}

	r.offer(title, GroupInline, edits, notes...)
}

type letting struct{ equals, semi int }

func (r *refactor) closesBlock(last int) bool {
	return r.is(last) != ";" && last+1 < len(r.all) && r.is(last+1) == "}"
}

func (r *refactor) letValue(held *binding, name int) (letting, bool) {
	if held.kind != Local || len(held.steps) > 0 || r.is(name-1) != kwLet {
		return letting{equals: 0, semi: 0}, false
	}

	equals := r.findTyped(name+1, len(r.all), "=", ";")
	semi := r.find(equals+1, len(r.all), ";")

	return letting{equals: equals, semi: semi},
		r.is(equals) == "=" && r.is(semi) == ";" && equals+1 < semi
}

func (r *refactor) replaced(name, value string, bound int, uses []int) []Rewrite {
	edits := make([]Rewrite, 0, len(uses))

	for _, use := range uses {
		text := r.wrapped(value, bound, use, use)
		if one := r.site(r.start(use)); one != nil && one.owner != nil && one.role == plain {
			text = name + ": " + value
		}

		edits = append(edits, change(r.from, r.start(use), r.stop(use), text))
	}

	return edits
}

func (r *refactor) usesOf(index, name int) []int {
	var uses []int

	for _, one := range r.sites {
		if one.bind == index && one.tok != name {
			uses = append(uses, one.tok)
		}
	}

	return uses
}

func (r *refactor) letSpan(name, semi int) Span {
	removed := Span{Start: r.start(name - 1), End: r.stop(semi)}

	if lines := ownLines(r.text, removed); lines != removed {
		return lines
	}

	removed.End = r.start(semi + 1)

	return removed
}

// place is the place of the lexeme at the offset, under a name that the selection does not hide.
func (r *refactor) place(offset int) int { return r.facts.at(offset) }

// unchanged tells whether the words of a value mean the same at every use.
func (r *refactor) unchanged(first, last int, uses []int) bool {
	for _, one := range r.sites {
		if one.bind < 0 || one.tok < first || one.tok > last {
			continue
		}

		name := r.binds[one.bind].name
		for _, use := range uses {
			if r.local(name, r.start(use)) != one.bind {
				return false
			}
		}

		if r.mutable(one.bind) && r.assignedAfter(one.bind, last, uses) {
			return false
		}
	}

	return true
}

func (r *refactor) assignedAfter(index, last int, uses []int) bool {
	end := slices.Max(uses)

	return slices.ContainsFunc(r.sites, func(one site) bool {
		text := r.operator(one.tok + 1).text
		if one.bind != index || one.tok <= last || precedence(text) != assigning {
			return false
		}

		// A use in the assigning statement still reads the value from before it.
		done := r.find(one.tok, len(r.all), ";")

		return end > done || r.looped(last, one.tok, uses)
	})
}

// looped tells whether a loop that starts after the value holds the assignment and a use, so
// that the use reads what an earlier turn assigned.
func (r *refactor) looped(last, assigned int, uses []int) bool {
	for pos := last + 1; pos < assigned; pos++ {
		if !slices.Contains([]string{kwFor, wordWhile, wordLoop}, r.is(pos)) {
			continue
		}

		open := r.find(pos+1, len(r.all), "{")
		if open >= len(r.all) || assigned > r.pair[open] {
			continue
		}

		if slices.ContainsFunc(
			uses,
			func(use int) bool { return use > pos && use < r.pair[open] },
		) {
			return true
		}
	}

	return false
}

// removedBlock is an item with its doc comments and the blank line that set it apart.
func removedBlock(text string, whole Span) Span {
	lines := ownLines(text, Span{Start: documented(text, whole.Start), End: whole.End})
	lines.Start = noted(text, lines.Start)

	switch {
	case strings.HasSuffix(text[:lines.Start], "\n\n"):
		lines.Start--
	case strings.HasPrefix(text[lines.End:], "\n"):
		lines.End++
	default:
	}

	return lines
}

func (r *refactor) inlineConst(found *Target) {
	home := r.reading(found.File)
	if home == nil {
		return
	}

	whole := found.Item.Whole
	equals := home.findTyped(home.place(found.Item.At.Start), len(home.all), "=", ";")
	semi := home.find(equals+1, len(home.all), ";")

	if home.is(equals) != "=" || home.is(semi) != ";" || home.stop(semi) > whole.End {
		return
	}

	held := constant{
		home: home, value: home.text[home.start(equals+1):home.stop(semi-1)],
		bound: home.boundOf(equals+1, semi-1),
	}

	lines := ownLines(home.text, Span{Start: documented(home.text, whole.Start), End: whole.End})
	if strings.HasPrefix(home.text[lines.End:], "\n") {
		lines.End++
	} else if strings.HasSuffix(home.text[:lines.Start], "\n\n") {
		lines.Start--
	}

	edits := []Rewrite{change(home.from, lines.Start, lines.End, "")}

	for _, ref := range r.of.References(*found) {
		edit, ok := r.constantUse(ref, held)
		if !ok {
			return
		}

		edits = append(edits, edit)
	}

	r.offer("Inline constant `"+found.Item.Name+"`", GroupInline, edits)
}

type constant struct {
	home  *refactor
	value string
	bound int
}

func (r *refactor) constantUse(ref Ref, held constant) (Rewrite, bool) {
	var none Rewrite

	there := r.reading(ref.File)
	named := slices.ContainsFunc(
		lex(held.value),
		func(one lexeme) bool { return one.class == word },
	)

	if there == nil || ref.InProof || ref.InContract || named && there.from != held.home.from {
		return none, false
	}

	if use, ok := there.useAt(ref.At.Start); ok {
		return removeUse(there.from, use.At.Start)
	}

	spot, ok := there.pathOf(ref.At.Start)
	if !ok {
		return none, false
	}

	return change(there.from, there.start(spot.first), there.stop(spot.last),
		there.wrapped(held.value, held.bound, spot.first, spot.last)), true
}

// pathOf is the places of the path that ends in the name at the offset.
func (r *refactor) pathOf(offset int) (stretch, bool) {
	one := r.site(offset)
	if one == nil {
		return stretch{first: 0, last: 0}, false
	}

	first := one.tok
	for r.is(first-1) == "::" && r.isWord(first-beyond) {
		first -= beyond
	}

	return stretch{first: first, last: one.tok}, true
}

// inlined is a function about to be put where it is called.
type inlined struct {
	home        *refactor
	item        *Item
	params      []local
	open, close int
	// tail is the place of the last expression of the body, or close.
	tail  int
	self  bool
	plain bool
}

func (r *refactor) callee(found *Target) (*inlined, bool) {
	home := r.reading(found.File)
	if home == nil || len(r.of.kin([]Target{*found})) > 1 {
		return nil, false
	}

	item := home.body(found.Item.Body.Start + 1)
	if item == nil || item.At != found.Item.At {
		return nil, false
	}

	open := home.place(item.Body.Start)
	out := &inlined{
		home: home, item: item, params: nil, self: false, open: open,
		close: min(home.pair[open], len(home.all)), tail: 0, plain: false,
	}

	if !out.straight() || !out.takesParameters() {
		return nil, false
	}

	out.tail = out.close
	if open+1 < out.close && home.is(out.close-1) != ";" {
		out.tail = home.statement(out.close, item)
	}

	out.plain = home.find(open+1, out.close, ";") == out.close && home.is(open+1) != kwLet

	return out, true
}

func (made *inlined) straight() bool {
	for pos := made.open + 1; pos < made.close; pos++ {
		found := made.home.is(pos)
		if found == wordReturn || found == "?" || found == made.item.Name {
			return false
		}
	}

	return true
}

func (made *inlined) takesParameters() bool {
	home := made.home

	for index := range home.binds {
		held := &home.binds[index]
		if !made.declares(held) {
			continue
		}

		if held.mode == ownSelf {
			made.self = true

			continue
		}

		if held.mode != annotated || len(held.steps) > 0 {
			return false
		}

		made.params = append(made.params, local{
			name: held.name, written: home.typeOfBinding(index, 0), pass: "", bind: index,
			assigned: false, used: false,
		})
	}

	slices.SortFunc(made.params, func(one, other local) int {
		return home.binds[one.bind].at.Start - home.binds[other.bind].at.Start
	})

	return true
}

func (made *inlined) declares(held *binding) bool {
	return held.kind == Param && held.mode != generic && held.at.Start >= made.item.At.Start &&
		held.at.Start < made.item.Body.Start
}

// arguments is the places of the first and last lexeme of each part between the commas.
func (r *refactor) arguments(open int, ending func(from, closed int) int) [][2]int {
	closed := min(r.pair[open], len(r.all))

	var out [][2]int

	for pos := open + 1; pos < closed; {
		from := pos
		if r.is(from) == kwMove {
			from++
		}

		if r.operator(from).text == "|" {
			from = r.find(from+1, closed, "|") + 1
		}

		next := ending(from, closed)
		out = append(out, [2]int{pos, next - 1})
		pos = next + 1
	}

	return out
}

func (r *refactor) typedComma(pos, end int) int { return r.findTyped(pos, end, ",") }

// comma is the comma that ends an argument, which the angle brackets of a turbofish may hold.
func (r *refactor) comma(pos, end int) int {
	for {
		found := r.find(pos, end, ",", "::")
		if r.is(found) != "::" {
			return found
		}

		pos = found + 1
		if r.is(pos) == "<" {
			pos = r.findTyped(pos+1, end, ">") + 1
		}
	}
}

// called is the place of the bracket that opens the arguments behind a name, or -1.
func (r *refactor) called(name int) int {
	pos := name + 1
	if r.is(pos) == "::" && r.is(pos+1) == "<" {
		pos = r.findTyped(pos+beyond, len(r.all), ">") + 1
	}

	if r.is(pos) != "(" {
		return -1
	}

	return pos
}

// passed is what a call gives the parameters: the words of the body to swap, and the lines to
// put ahead of it.
func (r *refactor) passed(made *inlined, args [][2]int, self string) ([]Rewrite, []string, bool) {
	var swaps []Rewrite

	var lets []string

	home := made.home

	if self != "" && self != kwSelf {
		swaps = append(swaps, made.swapped(-beyond, kwSelf, self)...)
	}

	for place, one := range made.params {
		first, last := args[place][0], args[place][1]
		value := r.text[r.start(first):r.stop(last)]

		switch {
		case slices.Contains([]string{one.name, "&" + one.name, "&mut " + one.name}, value):
		case first == last:
			swaps = append(swaps, made.swapped(one.bind, one.name, value)...)
		case made.plain:
			bracketed, ok := r.substitute(home, one, stretch{first: first, last: last})
			if !ok {
				return nil, nil, false
			}

			swaps = append(swaps, made.swapped(one.bind, one.name, bracketed)...)
		default:
			lets = append(lets, home.binding(one, value))
		}
	}

	return swaps, lets, true
}

func (r *refactor) substitute(home *refactor, one local, span stretch) (string, bool) {
	found, ok := r.loosest(span.first, span.last)
	if !ok || home.uses(one.bind) > 1 {
		return "", false
	}

	value := r.text[r.start(span.first):r.stop(span.last)]
	if found.bound < atom {
		value = "(" + value + ")"
	}

	return value, true
}

func (made *inlined) swapped(index int, name, value string) []Rewrite {
	var out []Rewrite

	for _, one := range made.home.sites {
		if made.means(&one, index, name) {
			text := value
			if one.owner != nil && one.role == plain && name != kwSelf {
				text = name + ": " + value
			}

			out = append(out, change(made.home.from, one.at.Start, one.at.End, text))
		}
	}

	return out
}

func (made *inlined) means(one *site, index int, name string) bool {
	if one.tok <= made.open {
		return false
	}

	return one.bind == index || name == kwSelf && one.name() == kwSelf && one.tok < made.close
}

func (r *refactor) binding(one local, value string) string {
	name := one.name
	if r.mutable(one.bind) {
		name = "mut " + name
	}

	if one.written != "" {
		name += ": " + one.written
	}

	return "let " + name + " = " + value + ";"
}

func (r *refactor) uses(index int) int {
	count := 0

	for _, one := range r.sites {
		if one.bind == index {
			count++
		}
	}

	return count - 1
}

// slice is the text between two offsets of the function, with the parameters swapped.
func (made *inlined) slice(start, end int, swaps []Rewrite) string {
	text := made.home.text

	slices.SortFunc(swaps, func(one, other Rewrite) int { return one.At.Start - other.At.Start })

	var out []byte

	done := start

	for _, one := range swaps {
		if one.At.Start >= done && one.At.End <= end {
			out = append(out, text[done:one.At.Start]...)
			out = append(out, one.Text...)
			done = one.At.End
		}
	}

	out = append(out, text[done:max(done, end)]...)

	return strings.Trim(string(out), " \t\r\n")
}

// putAt is the edit that puts the function where one call of it stands.
func (r *refactor) putAt(made *inlined, name int) (Rewrite, bool) {
	var none Rewrite

	open := r.called(name)
	if open < 0 {
		return none, false
	}

	from, reached := r.callStart(made, name)
	if !reached {
		return none, false
	}

	args := r.arguments(open, r.comma)
	if len(args) != len(made.params) {
		return none, false
	}

	swaps, lets, ok := r.passed(made, args, from.self)
	if !ok {
		return none, false
	}

	closed := r.pair[open]
	if made.plain {
		return r.expressed(made, swaps, from.start, closed)
	}

	return r.spliced(made, swaps, lets, from.start, closed)
}

type callHead struct {
	self  string
	start int
}

func (r *refactor) callStart(made *inlined, name int) (callHead, bool) {
	out := callHead{self: "", start: name}

	for r.is(out.start-1) == "::" && r.isWord(out.start-beyond) {
		out.start -= beyond
	}

	if r.is(out.start-1) != "." {
		return out, !made.self
	}

	receiver := out.start - beyond
	if !made.self || !r.isWord(receiver) || r.is(receiver-1) == "." || r.is(receiver-1) == "::" {
		return out, false
	}

	return callHead{self: r.is(receiver), start: receiver}, true
}

// expressed puts a body of one expression in the place of a call.
func (r *refactor) expressed(made *inlined, swaps []Rewrite, start, closed int) (Rewrite, bool) {
	var none Rewrite

	home := made.home
	if made.open+1 >= made.close {
		return none, false
	}

	bound := home.boundOf(made.open+1, made.close-1)
	value := made.slice(home.stop(made.open), home.start(made.close), swaps)
	value = reindent(
		value,
		indentAt(home.text, home.start(made.open+1)),
		indentAt(r.text, r.start(start)),
	)

	return change(
		r.from,
		r.start(start),
		r.stop(closed),
		r.wrapped(value, bound, start, closed),
	), true
}

// spliced puts the statements of a body where a call was a statement of its own.
func (r *refactor) spliced(
	made *inlined, swaps []Rewrite, lets []string, start, closed int,
) (Rewrite, bool) {
	var none Rewrite

	home := made.home
	body := r.body(r.start(start))

	if body == nil {
		return none, false
	}

	from := r.statement(start, body)
	semi := r.is(closed+1) == ";"

	if !semi && r.is(closed+1) != "}" {
		return none, false
	}

	stmts := made.slice(home.stop(made.open), home.start(made.tail), swaps)
	tail := ""

	if made.tail < made.close {
		tail = made.slice(home.start(made.tail), home.start(made.close), swaps)
	}

	out := &splice{parts: slices.Clone(lets), start: start, end: closed, semi: semi}
	if stmts != "" {
		out.parts = append(out.parts, stmts)
	}

	if !r.placeTail(out, tail, from) {
		return none, false
	}

	inner := indentAt(home.text, home.start(made.open+1))
	text := reindent(
		strings.Join(out.parts, "\n"+inner),
		inner,
		indentAt(r.text, r.start(out.start)),
	)
	span := Span{Start: r.start(out.start), End: r.stop(out.end)}

	if text == "" {
		span = ownLines(r.text, span)
	}

	return change(r.from, span.Start, span.End, text), true
}

type splice struct {
	parts      []string
	start, end int
	semi       bool
}

func (r *refactor) placeTail(out *splice, tail string, from int) bool {
	switch {
	case from == out.start:
		if out.semi {
			out.end++

			if tail != "" {
				tail += ";"
			}
		}

		if tail != "" {
			out.parts = append(out.parts, tail)
		}
	case r.is(out.start-1) == "=" && out.semi && tail != "":
		lhs := strings.TrimSpace(r.text[r.start(from):r.start(out.start-1)])
		bare := strings.TrimPrefix(strings.TrimPrefix(lhs, "let "), "mut ")
		out.end++

		if tail != bare {
			out.parts = append(out.parts, lhs+" = "+tail+";")
		}

		out.start = from
	default:
		return false
	}

	return true
}

// portable tells whether the body can be read in another file.
func (r *refactor) portable(made *inlined) bool {
	home := made.home

	for _, one := range home.sites {
		if one.bind < 0 && one.tok > made.open && one.tok < made.close && one.role == plain {
			if found := r.of.At(home.from.path, one.at.Start); len(found) > 0 && found[0].Local {
				return false
			}
		}
	}

	return true
}

func (r *refactor) inlineFunction(found *Target) {
	made, ok := r.callee(found)
	if !ok {
		return
	}

	out := &inlining{edits: nil, calls: 0, elsewhere: false}

	for _, ref := range r.of.References(*found) {
		if !r.inlineAt(out, made, ref) {
			return
		}
	}

	if out.calls == 0 {
		return
	}

	var notes []string

	title := "Inline function `" + found.Item.Name + "`"
	if len(made.item.Clauses) > 0 {
		title += " (its conditions are dropped)"
		notes = []string{"the conditions of " + found.Item.Name + " are no longer stated"}
	}

	if out.elsewhere && !r.portable(made) {
		notes = append(notes, "check that the names of the body are in scope at every call")
	}

	if made.item.Public {
		notes = append(notes, found.Item.Name+" is public and stays declared")
	} else {
		removed := removedBlock(made.home.text, made.item.Whole)
		out.edits = append(out.edits, change(made.home.from, removed.Start, removed.End, ""))
	}

	r.offer(title, GroupInline, out.edits, notes...)
}

type inlining struct {
	edits     []Rewrite
	calls     int
	elsewhere bool
}

func (r *refactor) inlineAt(out *inlining, made *inlined, ref Ref) bool {
	there := r.reading(ref.File)
	if there == nil || ref.InProof || ref.InContract {
		return false
	}

	if use, ok := there.useAt(ref.At.Start); ok {
		if edit, removed := removeUse(there.from, use.At.Start); removed && !made.item.Public {
			out.edits = append(out.edits, edit)
		}

		return true
	}

	one := there.site(ref.At.Start)
	if one == nil {
		return false
	}

	edit, ok := there.putAt(made, one.tok)
	if !ok {
		return false
	}

	out.edits = append(out.edits, edit)
	out.elsewhere = out.elsewhere || there.from != made.home.from
	out.calls++

	return true
}

// noted is where the comment starts that an extraction put over a function, or the function.
func noted(text string, start int) int {
	above, marked := start, false

	for above > 0 {
		line := lineStart(text, above-1)
		if !strings.HasPrefix(strings.TrimSpace(text[line:above]), "//") {
			break
		}

		marked = marked || strings.Contains(text[line:above], checkMe)
		above = line
	}

	if marked {
		return above
	}

	return start
}

// listed is one function whose parameter list and calls a change of signature edits.
type listed struct {
	of    *refactor
	parts [][2]int
	open  int
	self  int
}

// parameters is the list of the function declared at the lexeme.
func (r *refactor) parameters(name int) (listed, bool) {
	var none listed

	open := name + 1
	if r.is(open) == "<" {
		open = r.findTyped(open+1, len(r.all), "(")
	}

	if r.is(name-1) != "fn" || r.is(open) != "(" {
		return none, false
	}

	out := listed{of: r, parts: r.arguments(open, r.typedComma), open: open, self: 0}

	if len(out.parts) > 0 {
		for pos := out.parts[0][0]; pos <= out.parts[0][1] && r.is(pos) != ":"; pos++ {
			if r.is(pos) == kwSelf {
				out.self = 1
			}
		}
	}

	return out, true
}

// declaration is the function whose name or parameter the cursor is on, with the parameter's
// place in its list or -1.
func (r *refactor) declaration() (Target, int, bool) {
	if index := r.bindingAt(); index >= 0 {
		return r.declaringParameter(&r.binds[index])
	}

	found, ok := r.target(Func)

	return found, -1, ok
}

func (r *refactor) declaringParameter(held *binding) (Target, int, bool) {
	var none Target

	if held.kind != Param || held.mode != annotated && held.mode != ownSelf {
		return none, 0, false
	}

	for place := range r.file.Items {
		item := &r.file.Items[place]
		if item.Kind != Func || held.at.Start < item.At.End || held.at.Start >= item.Body.Start {
			continue
		}

		list, ok := r.parameters(r.place(item.At.Start))
		if !ok {
			return none, 0, false
		}

		index := slices.IndexFunc(list.parts, func(part [2]int) bool {
			return r.start(part[0]) <= held.at.Start && held.at.Start < r.stop(part[1])
		})
		found := Target{
			File:    r.from.path,
			Item:    *item,
			Package: "",
			Version: "",
			Local:   true,
			Sure:    Exact,
		}

		return found, index, index >= list.self
	}

	return none, 0, false
}

// comb joins the edits that change one list, in the declaration or at a call.
type comb func(of *refactor, open int, parts [][2]int, skip int) []piece

// piece is one edit of a list. Where take is a span, the edit writes what stands there, with
// the edits of the calls inside it.
type piece struct {
	Rewrite

	take Span
}

func plainly(edit Rewrite) piece { return piece{Rewrite: edit, take: Span{Start: 0, End: 0}} }

// holds tells whether the other piece is part of what this one replaces.
func (p *piece) holds(other *piece) bool {
	if p.File != other.File || p.At.Start == p.At.End || p.At == other.At {
		return false
	}

	if other.At.Start == other.At.End {
		return p.At.Start < other.At.Start && other.At.Start < p.At.End
	}

	return p.At.Start <= other.At.Start && other.At.End <= p.At.End
}

// joined is the edits of nested calls as edits that do not overlap.
func joined(pieces []piece, texts func(string) string) []Rewrite {
	render := &renderer{pieces: pieces, texts: texts}

	var out []Rewrite

	files := []string{}
	for index := range pieces {
		if !slices.Contains(files, pieces[index].File) {
			files = append(files, pieces[index].File)
		}
	}

	for _, file := range files {
		for _, one := range render.outer(file, nil) {
			edit := one.Rewrite
			edit.Text = render.written(one)
			out = append(out, edit)
		}
	}

	return out
}

type renderer struct {
	texts  func(string) string
	pieces []piece
}

func (p *piece) inside(file string, span *Span) bool {
	return p.File == file &&
		(span == nil || span.Start <= p.At.Start && p.At.End <= span.End && p.At != *span)
}

func (r *renderer) outer(file string, span *Span) []*piece {
	var out []*piece

	for index := range r.pieces {
		one := &r.pieces[index]
		if !one.inside(file, span) {
			continue
		}

		if !slices.ContainsFunc(r.pieces, func(other piece) bool {
			return other.holds(one) && other.inside(file, span)
		}) {
			out = append(out, one)
		}
	}

	slices.SortStableFunc(out, func(one, other *piece) int { return one.At.Start - other.At.Start })

	return out
}

func (r *renderer) written(one *piece) string {
	if one.take.End > one.take.Start {
		return r.render(one.File, one.take)
	}

	return one.Text
}

func (r *renderer) render(file string, span Span) string {
	var made []byte

	text, done := r.texts(file), span.Start

	for _, one := range r.outer(file, &span) {
		made = append(made, text[done:one.At.Start]...)
		made = append(made, r.written(one)...)
		done = one.At.End
	}

	return string(append(made, text[done:span.End]...))
}

func swapParts(left, right int) comb {
	return func(list *refactor, _ int, parts [][2]int, skip int) []piece {
		one, other := parts[left-skip], parts[right-skip]
		span := func(part [2]int) Span {
			return Span{Start: list.start(part[0]), End: list.stop(part[1])}
		}

		return []piece{
			{
				Rewrite: change(list.from, list.start(one[0]), list.stop(one[1]), ""),
				take:    span(other),
			},
			{
				Rewrite: change(list.from, list.start(other[0]), list.stop(other[1]), ""),
				take:    span(one),
			},
		}
	}
}

func dropPart(index int) comb {
	return func(list *refactor, open int, parts [][2]int, skip int) []piece {
		place := index - skip

		var start, end int

		switch {
		case place+1 < len(parts):
			start, end = list.start(parts[place][0]), list.start(parts[place+1][0])
		case place > 0:
			start, end = list.stop(parts[place-1][1]), list.stop(parts[place][1])
		default:
			start, end = list.stop(open), list.start(list.pair[open])
		}

		return []piece{plainly(change(list.from, start, end, ""))}
	}
}

func addPart(text string) comb {
	return func(list *refactor, open int, parts [][2]int, _ int) []piece {
		place, added := list.stop(open), text
		if len(parts) > 0 {
			place, added = list.stop(parts[len(parts)-1][1]), ", "+text
		}

		return []piece{plainly(change(list.from, place, place, added))}
	}
}

// resigned is one change of a signature, over the declarations that share it and their calls.
type resigned struct {
	seen    map[declaration]bool
	edits   []piece
	notes   []string
	dropped int
}

func (r *refactor) resign(found *Target, count, dropped int, declared, made comb) resignation {
	out := &resigned{edits: nil, notes: nil, seen: map[declaration]bool{}, dropped: dropped}
	none := resignation{edits: nil, notes: nil}
	kin := r.of.kin([]Target{*found})

	for index := range kin {
		one := kin[index]

		home := r.reading(one.File)
		if home == nil {
			return none
		}

		list, ok := home.parameters(home.place(one.Item.At.Start))
		if !ok || len(list.parts) != count {
			return none
		}

		if !out.seen[declaration{file: home.from.path, at: home.start(list.open)}] {
			out.seen[declaration{file: home.from.path, at: home.start(list.open)}] = true
			out.edits = append(out.edits, declared(home, list.open, list.parts, 0)...)
		}

		for _, ref := range r.of.References(one) {
			if !r.resignCall(out, ref, &list, count, made) {
				return none
			}
		}
	}

	return resignation{
		edits: joined(out.edits, func(file string) string { return r.reading(file).text }),
		notes: out.notes,
	}
}

type resignation struct {
	edits []Rewrite
	notes []string
}

func (r *refactor) resignCall(out *resigned, ref Ref, list *listed, count int, made comb) bool {
	there := r.reading(ref.File)
	if there == nil {
		return true
	}

	one := there.site(ref.At.Start)
	if one == nil || out.seen[declaration{file: there.from.path, at: one.at.Start}] {
		return true
	}

	out.seen[declaration{file: there.from.path, at: one.at.Start}] = true

	if _, used := there.useAt(one.at.Start); used || there.is(one.tok-1) == "fn" {
		return true
	}

	if ref.InProof || ref.InContract {
		out.note("a condition or a proof names the function: check what it says")

		return true
	}

	open := there.called(one.tok)
	if open < 0 {
		out.note("the function is also passed as a value: check those places")

		return true
	}

	return there.resignArguments(out, open, count, list.skipped(there, one.tok), made)
}

func (l *listed) skipped(there *refactor, name int) int {
	if there.is(name-1) == "." {
		return l.self
	}

	return 0
}

func (r *refactor) resignArguments(out *resigned, open, count, skip int, made comb) bool {
	args := r.arguments(open, r.comma)
	if len(args) != count-skip {
		return false
	}

	out.edits = append(out.edits, made(r, open, args, skip)...)

	if out.dropped >= 0 && r.runs(args[out.dropped-skip]) {
		out.note("an argument that was removed no longer runs: check that nothing needed it")
	}

	return true
}

// runs says whether an expression calls something or can leave the function.
func (r *refactor) runs(part [2]int) bool {
	for pos := part[0]; pos <= part[1]; pos++ {
		if r.is(pos) == "(" || r.is(pos) == "?" {
			return true
		}
	}

	return false
}

func (o *resigned) note(text string) {
	if !slices.Contains(o.notes, text) {
		o.notes = append(o.notes, text)
	}
}

func (r *refactor) signature() {
	found, index, declared := r.declaration()
	if !declared {
		return
	}

	home := r.reading(found.File)
	if home == nil {
		return
	}

	list, ok := home.parameters(home.place(found.Item.At.Start))
	if !ok {
		return
	}

	count := len(list.parts)
	offerDropping := func(title string, dropped int, declared, made comb) {
		out := r.resign(&found, count, dropped, declared, made)
		r.offer(title, GroupRewrite, out.edits, out.notes...)
	}
	offer := func(title string, declared, made comb) { offerDropping(title, -1, declared, made) }

	if index < 0 {
		offer(
			"Add a parameter to `"+found.Item.Name+"`",
			addPart("added: "+unitText),
			addPart(unitText),
		)

		return
	}

	name := home.parameterName(list.parts[index])

	if index > list.self {
		offer(
			"Move parameter `"+name+"` left",
			swapParts(index-1, index),
			swapParts(index-1, index),
		)
	}

	if index+1 < count {
		offer(
			"Move parameter `"+name+"` right",
			swapParts(index, index+1),
			swapParts(index, index+1),
		)
	}

	if !home.needed(&found.Item, name) {
		offerDropping("Remove parameter `"+name+"`", index, dropPart(index), dropPart(index))
	}
}

func (r *refactor) parameterName(part [2]int) string {
	for pos := part[0]; pos <= part[1]; pos++ {
		if r.isWord(pos) && r.is(pos) != kwMut {
			return r.is(pos)
		}
	}

	return ""
}

// needed tells whether the body or a condition of the function names the parameter.
func (r *refactor) needed(item *Item, name string) bool {
	return slices.ContainsFunc(r.sites, func(one site) bool {
		return one.name() == name && one.at.Start >= item.At.End && one.at.Start < item.Whole.End &&
			(one.at.Start >= item.Body.Start || slices.ContainsFunc(item.Clauses, func(clause Clause) bool {
				return clause.At.Start <= one.at.Start && one.at.Start < clause.At.End
			}))
	})
}

func (r *refactor) arms() {
	around := r.matchAt()
	head, open := around.first, around.last

	if open < 0 || r.pair[open] >= len(r.all) {
		return
	}

	arms := r.patterns(open)
	if arms.covered == nil {
		return
	}

	enum := r.variants(head, open, arms.first)
	missing := missingArms(enum.cases, arms.covered, cmp.Or(arms.prefix, enum.name))

	if len(missing) > 0 {
		r.offer("Add the missing match arms", GroupRewrite, r.closing(open, missing),
			"write what each new arm gives")
	}
}

func (r *refactor) matchAt() stretch {
	out := stretch{first: -1, last: -1}

	for pos := range r.all {
		if r.is(pos) != kwMatch {
			continue
		}

		brace := r.find(pos+1, len(r.all), "{")
		if r.is(brace) == "{" && r.start(pos) <= r.at.Start && r.at.Start <= r.stop(r.pair[brace]) {
			out = stretch{first: pos, last: brace}
		}
	}

	return out
}

func missingArms(variants []variant, covered []string, prefix string) []string {
	var missing []string

	for _, one := range variants {
		if !slices.Contains(covered, one.name) {
			pattern := one.name + one.holds
			if prefix != "" {
				pattern = prefix + "::" + pattern
			}

			missing = append(missing, pattern+" => "+todo+",")
		}
	}

	return missing
}

// patterns reads the arms of a match: the place of the first path, what stands before its
// variant, and the variants covered. The variants are nil where an arm takes everything.
func (r *refactor) patterns(open int) matched {
	closed := r.pair[open]
	out := matched{first: -1, prefix: "", covered: []string{}}

	for arm := open + 1; arm < closed; {
		arrow := r.find(arm, closed, "=>")
		if arrow >= closed {
			break
		}

		guard := r.find(arm, arrow, "if")
		if !r.armPatterns(&out, arm, guard, arrow) {
			return matched{first: -1, prefix: "", covered: nil}
		}

		if r.is(arrow+1) == "{" {
			arm = r.after(arrow + 1)
		} else {
			arm = r.find(arrow+1, closed, ",")
		}

		if r.is(arm) == "," {
			arm++
		}
	}

	return out
}

type matched struct {
	prefix  string
	covered []string
	first   int
}

func (r *refactor) armPatterns(out *matched, arm, guard, arrow int) bool {
	for pos := arm; pos < guard; pos = r.find(pos, guard, "|") + 1 {
		if r.is(pos) == "|" {
			continue
		}

		end := r.pathEnd(pos)
		name := r.is(end)
		initial, _ := utf8.DecodeRuneInString(name)
		binds := end == pos && (name == "_" || r.isWord(pos) && !unicode.IsUpper(initial))

		switch {
		case guard < arrow:
		case binds:
			return false
		default:
			out.covered = append(out.covered, name)
		}

		r.notePath(out, pos, end)
	}

	return true
}

func (r *refactor) pathEnd(pos int) int {
	for r.is(pos+1) == "::" && r.isWord(pos+beyond) {
		pos += beyond
	}

	return pos
}

func (r *refactor) notePath(out *matched, pos, end int) {
	initial, _ := utf8.DecodeRuneInString(r.is(end))
	if out.first >= 0 || !r.isWord(end) || !unicode.IsUpper(initial) {
		return
	}

	out.first = end

	if end > pos {
		out.prefix = r.text[r.start(pos):r.stop(end-beyond)]
	}
}

// variant is a case of an enum and the pattern for what it holds.
type variant struct{ name, holds string }

// variants is the cases of what the match takes apart, and the name of their enum.
func (r *refactor) variants(head, open, pattern int) enumeration {
	enum := r.matchedEnum(head, open)

	if enum == nil && pattern >= 0 {
		if known := builtinVariants(r.is(pattern)); known != nil {
			return enumeration{cases: known, name: ""}
		}

		enum = r.enumOfPattern(pattern)
	}

	if enum == nil {
		return enumeration{cases: nil, name: ""}
	}

	return enumeration{cases: r.casesOf(enum), name: enum.Item.Name}
}

type enumeration struct {
	name  string
	cases []variant
}

func (r *refactor) matchedEnum(head, open int) *Target {
	held := r.of.reader(r.from).value(head+1, open)
	if held != nil && held.item != nil && held.item.Item.Kind == Enum {
		return held.item
	}

	return nil
}

func builtinVariants(name string) []variant {
	switch name {
	case kwSome, wordNone:
		return []variant{{name: kwSome, holds: anyOne}, {name: wordNone, holds: ""}}
	case "Ok", wordErr:
		return []variant{{name: "Ok", holds: anyOne}, {name: wordErr, holds: anyOne}}
	default:
		return nil
	}
}

func (r *refactor) enumOfPattern(pattern int) *Target {
	found := r.of.At(r.from.path, r.start(pattern))
	if len(found) != 1 || found[0].Item.Kind != Variant {
		return nil
	}

	return r.enumOf(&found[0])
}

func (r *refactor) casesOf(enum *Target) []variant {
	home := r.reading(enum.File)
	if home == nil {
		return nil
	}

	var out []variant

	for index := range home.file.Items {
		item := &home.file.Items[index]
		if item.Kind != Variant || item.At.Start < enum.Item.Body.Start ||
			item.At.End > enum.Item.Body.End {
			continue
		}

		out = append(out, variant{name: item.Name, holds: home.holding(home.place(item.At.Start))})
	}

	return out
}

func (r *refactor) holding(name int) string {
	switch r.is(name + 1) {
	case "(":
		fields := len(r.arguments(name+1, r.typedComma))

		return "(" + strings.TrimSuffix(strings.Repeat("_, ", fields), ", ") + ")"
	case "{":
		return " { .. }"
	default:
		return ""
	}
}

func (r *refactor) enumOf(held *Target) *Target {
	home := r.reading(held.File)
	if home == nil {
		return nil
	}

	item := home.holder(Enum, held.Item.At.Start)
	if item == nil {
		return nil
	}

	return &Target{File: held.File, Item: *item, Package: "", Version: "", Local: true, Sure: Exact}
}

// closing adds lines ahead of the brace that closes a block, one level further in than it.
func (r *refactor) closing(open int, lines []string) []Rewrite {
	closed := r.pair[open]
	indent := indentAt(r.text, r.start(open))
	top := lineStart(r.text, r.start(closed))
	out := make([]string, 0, len(lines))

	for _, line := range lines {
		out = append(out,
			indent+indentStep+strings.ReplaceAll(line, "\n", "\n"+indent+indentStep)+"\n")
	}

	added := strings.Join(out, "")

	var edits []Rewrite

	if strings.TrimSpace(r.text[top:r.start(closed)]) != "" {
		top, added = r.start(closed), "\n"+added+indent
	}

	if last := r.is(closed - 1); closed-1 > open && last != "," && last != "}" {
		edits = append(edits, change(r.from, r.stop(closed-1), r.stop(closed-1), ","))
	}

	return append(edits, change(r.from, top, top, added))
}

// methods offers the methods of a trait that an impl does not have.
func (r *refactor) methods() {
	impl := r.implAt()
	if impl == nil || impl.Body.End == 0 {
		return
	}

	open := r.place(impl.Body.Start)

	trait, ok := r.implemented(impl, open)
	if !ok {
		return
	}

	missing := r.lacking(&trait, impl)
	if len(missing) == 0 {
		return
	}

	closed := r.pair[open]
	added := strings.Join(missing, "\n\n")
	indent := indentAt(r.text, r.start(open))
	added = indent + indentStep + reindent(added, "", indent+indentStep) + "\n"

	top := lineStart(r.text, r.start(closed))
	if strings.TrimSpace(r.text[top:r.start(closed)]) != "" {
		top, added = r.start(closed), "\n"+added+indent
	} else if closed > open+1 {
		added = "\n" + added
	}

	r.offer("Add the missing methods of "+trait.Item.Name, GroupRewrite,
		[]Rewrite{change(r.from, top, top, added)}, "write the body of each new method")
}

func (r *refactor) implAt() *Item {
	var impl *Item

	for index := range r.file.Items {
		item := &r.file.Items[index]
		if item.Kind == Impl && item.Whole.Start <= r.at.Start && r.at.Start <= item.Whole.End {
			impl = item
		}
	}

	return impl
}

func (r *refactor) implemented(impl *Item, open int) (Target, bool) {
	var none Target

	between := r.findTyped(r.place(impl.Whole.Start), open, kwFor)
	if r.is(between) != kwFor {
		return none, false
	}

	name := between - 1
	for depth := 0; name > 0 && (depth > 0 || r.is(name) == ">"); name-- {
		switch r.is(name) {
		case ">":
			depth++
		case "<":
			depth--
		default:
		}
	}

	found := r.of.At(r.from.path, r.start(name))
	if len(found) != 1 || found[0].Item.Kind != Trait {
		return none, false
	}

	return found[0], true
}

// lacking is a method for each one that the trait asks for and the impl does not have.
func (r *refactor) lacking(trait *Target, impl *Item) []string {
	home := r.reading(trait.File)
	if home == nil {
		return nil
	}

	held := r.methodsOf(impl)

	var out []string

	for index := range home.file.Items {
		item := &home.file.Items[index]
		if !asked(item, trait) || held[item.Name] {
			continue
		}

		end := item.Whole.End
		for _, clause := range item.Clauses {
			end = min(end, clause.At.Start)
		}

		head := strings.TrimRight(home.text[item.Whole.Start:end], " \t\r\n;")
		head = reindent(head, indentAt(home.text, item.Whole.Start), "")
		out = append(out, head+" {\n"+indentStep+todo+"\n}")
	}

	return out
}

func (r *refactor) methodsOf(impl *Item) map[string]bool {
	held := map[string]bool{}

	for index := range r.file.Items {
		item := &r.file.Items[index]
		if item.Kind == Func && item.At.Start > impl.Body.Start && item.At.End < impl.Body.End {
			held[item.Name] = true
		}
	}

	return held
}

func asked(item *Item, trait *Target) bool {
	return item.Kind == Func && item.At.Start >= trait.Item.Body.Start &&
		item.At.End <= trait.Item.Body.End && item.Body.End <= 0
}

func movable() []Kind { return []Kind{Func, Struct, Enum, Const, Trait} }

// crateDir is the folder that the root of the crate of a file is in.
func crateDir(name string) string {
	if found := strings.LastIndex("/"+name, "/src/"); found >= 0 {
		return ("/" + name)[1 : found+len("/src/")]
	}

	return path.Dir(name) + "/"
}

func (r *refactor) move() {
	item := r.movableAt()
	if item == nil || !standsAlone(item) {
		return
	}

	crate := crateDir(r.from.path)
	offered := 0

	for _, name := range r.of.paths() {
		if name == r.from.path || crateDir(name) != crate || offered == maxTargets {
			continue
		}

		target := r.reading(name)
		if target == nil || target.from == r.from || target.declaresNamed(item.Name) {
			continue
		}

		offered++

		r.moveTo(item, target)
	}
}

func standsAlone(item *Item) bool {
	return !item.Test && item.Container == "" && item.Name != "main"
}

func (r *refactor) movableAt() *Item {
	var item *Item

	for index := range r.file.Items {
		one := &r.file.Items[index]
		if one.At.Start <= r.at.Start && r.at.Start <= one.At.End &&
			slices.Contains(movable(), one.Kind) {
			item = one
		}
	}

	return item
}

func (r *refactor) declaresNamed(name string) bool {
	return slices.ContainsFunc(r.file.Items, func(one Item) bool {
		return one.Container == "" && one.Name == name && one.Kind != Impl
	})
}

// shifting is one item on its way to another module.
type shifting struct {
	from, to *refactor
	item     *Item
	edits    []Rewrite
	notes    []string
	// added are the paths that the new home already gets a use for.
	added []string
	block Span
}

func inCrate(module, name string) string {
	if module == "" {
		return kwCrate + "::" + name
	}

	return kwCrate + "::" + module + "::" + name
}

func (r *refactor) moveTo(item *Item, target *refactor) {
	start := lineStart(r.text, documented(r.text, item.Whole.Start))
	end := len(r.text)

	if found := strings.IndexByte(r.text[item.Whole.End:], '\n'); found >= 0 {
		end = item.Whole.End + found + 1
	}

	made := &shifting{
		from: r, to: target, item: item, edits: nil, notes: nil,
		block: Span{Start: start, End: end}, added: nil,
	}

	made.uses()

	if !made.references() {
		return
	}

	removed := made.block

	switch {
	case strings.HasPrefix(r.text[removed.End:], "\n"):
		removed.End++
	case strings.HasSuffix(r.text[:removed.Start], "\n\n"):
		removed.Start--
	default:
	}

	text := made.moved()
	gap := "\n"

	switch {
	case target.text == "":
		gap = ""
	case !strings.HasSuffix(target.text, "\n"):
		gap = "\n\n"
	default:
	}

	made.edits = append(made.edits,
		change(r.from, removed.Start, removed.End, ""),
		change(target.from, len(target.text), len(target.text), gap+text))

	name := "module `" + target.from.module + "`"
	if target.from.module == "" {
		name = "the crate root"
	}

	r.offer("Move `"+item.Name+"` to "+name, GroupMove, made.edits, made.notes...)
}

func (m *shifting) moved() string {
	text := strings.TrimRight(m.from.text[m.block.Start:m.block.End], "\n") + "\n"
	isPrivate := func(one string) bool { return one == privateNote }

	if !m.item.Public && slices.Contains(m.notes, privateNote) {
		m.notes = slices.DeleteFunc(m.notes, isPrivate)
		text = m.visible(text)
		m.notes = append(
			m.notes,
			m.item.Name+" is now pub(crate), so that other modules still reach it",
		)
	}

	m.notes = slices.DeleteFunc(m.notes, isPrivate)

	return text
}

func (m *shifting) note(text string) {
	if !slices.Contains(m.notes, text) {
		m.notes = append(m.notes, text)
	}
}

// visible puts pub(crate) before the keyword of the item.
func (m *shifting) visible(text string) string {
	pos := m.from.place(m.item.At.Start) - 1
	for slices.Contains([]string{kwConst, kwAsync, kwUnsafe, kwExtern}, m.from.is(pos-1)) {
		pos--
	}

	keyword := m.from.start(pos) - m.block.Start

	return text[:keyword] + "pub(crate) " + text[keyword:]
}

func (m *shifting) inside(
	offset int,
) bool {
	return m.block.Start <= offset && offset < m.block.End
}

// uses settles what the item names: the new home has to reach it too.
func (m *shifting) uses() {
	needed := map[string]bool{}

	for index := range m.from.sites {
		m.reach(&m.from.sites[index], needed)
	}
}

func (m *shifting) reach(one *site, needed map[string]bool) {
	home := m.from
	if !m.names(one) {
		return
	}

	head := one.parts[0]

	named := func(use Use) bool { return use.Name == head }
	if index := slices.IndexFunc(home.file.Uses, named); index >= 0 {
		m.carry(&home.file.Uses[index])

		return
	}

	if len(one.parts) > 1 || head == m.item.Name {
		return
	}

	found, ok := m.neighbour(one)
	if !ok || needed[head] {
		return
	}

	needed[head] = true
	m.need(inCrate(home.from.module, head))

	if !found.Item.Public {
		m.note(head + " is private to its module: make it visible to " + m.item.Name)
	}
}

func (m *shifting) names(one *site) bool {
	return m.inside(one.at.Start) && one.bind < 0 && one.role == plain &&
		one.at.Start != m.item.At.Start
}

func (m *shifting) neighbour(one *site) (Target, bool) {
	home := m.from.from

	found := m.from.of.At(home.path, one.at.Start)
	if len(found) != 1 || found[0].File != home.path || found[0].Item.Container != "" ||
		m.inside(found[0].Item.At.Start) {
		var none Target

		return none, false
	}

	return found[0], true
}

// need gives the new home a use, unless it has it.
func (m *shifting) need(name string) {
	if slices.Contains(m.added, name) ||
		slices.ContainsFunc(m.to.file.Uses, func(use Use) bool { return use.Path == name }) {
		return
	}

	m.added = append(m.added, name)
	edit := addUse(m.to.from, name)

	same := func(one Rewrite) bool { return one.File == edit.File && one.At == edit.At }
	if index := slices.IndexFunc(m.edits, same); index >= 0 {
		m.edits[index].Text = "use " + name + ";\n" + m.edits[index].Text

		return
	}

	m.edits = append(m.edits, edit)
}

// carry takes a use of the old home along, and drops it there when only the item needed it.
func (m *shifting) carry(use *Use) {
	if use.Path != inCrate(m.to.from.module, use.Name) {
		m.need(use.Path)
	}

	stays := slices.ContainsFunc(m.from.sites, func(one site) bool {
		return one.parts[0] == use.Name && one.at.Start != use.At.Start && !m.inside(one.at.Start)
	})
	if stays {
		return
	}

	if edit, ok := removeUse(m.from.from, use.At.Start); ok && !slices.Contains(m.edits, edit) {
		m.edits = append(m.edits, edit)
	}
}

// references points every place that names the item at its new home.
func (m *shifting) references() bool {
	found := Target{
		File: m.from.from.path, Item: *m.item, Package: "", Version: "", Local: true, Sure: Exact,
	}
	moved := &repointed{path: inCrate(m.to.from.module, m.item.Name), fromSource: false}

	for _, ref := range m.from.of.References(found) {
		if !m.repoint(ref, moved) {
			return false
		}
	}

	if moved.fromSource &&
		!slices.ContainsFunc(
			m.from.file.Uses,
			func(use Use) bool { return use.Path == moved.path },
		) {
		m.edits = append(m.edits, addUse(m.from.from, moved.path))
	}

	return true
}

type repointed struct {
	path       string
	fromSource bool
}

func (m *shifting) repoint(ref Ref, moved *repointed) bool {
	there := m.from.reading(ref.File)
	if there == nil || ref.InProof || ref.InContract {
		m.note("a condition or a proof names " + m.item.Name + ": check its path")

		return true
	}

	if there.from == m.from.from && m.inside(ref.At.Start) {
		return true
	}

	if there.from != m.to.from {
		m.note(privateNote)
	}

	if use, ok := there.useAt(ref.At.Start); ok {
		return m.reuse(there, &use, moved.path)
	}

	return m.repath(there, ref.At.Start, moved)
}

func (m *shifting) repath(there *refactor, offset int, moved *repointed) bool {
	found, ok := there.pathOf(offset)
	if !ok {
		return false
	}

	switch {
	case found.first != found.last:
		m.edits = append(
			m.edits,
			change(there.from, there.start(found.first), there.stop(found.last), moved.path),
		)
	case there.from == m.from.from:
		moved.fromSource = true
	default:
	}

	return true
}

// reuse rewrites the use of the item in one file.
func (m *shifting) reuse(there *refactor, use *Use, moved string) bool {
	if there.from == m.to.from {
		edit, ok := removeUse(there.from, use.At.Start)
		if ok {
			m.edits = append(m.edits, edit)
		}

		return ok
	}

	found, ok := there.pathOf(use.At.Start)
	if !ok || there.is(found.first-1) == "{" || there.is(found.first-1) == "," ||
		there.is(found.first-1) == "::" {
		return false
	}

	m.edits = append(
		m.edits,
		change(there.from, there.start(found.first), there.stop(found.last), moved),
	)

	return true
}
