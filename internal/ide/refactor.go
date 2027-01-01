package ide

import (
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
	indentStep = "    "
	checkMe    = "// check me"
	unknown    = "_"
	unit       = "()"
	todo       = "todo!()"
	postfix    = 14
	prefixed   = 13
	casting    = 12
	atom       = 100
	maxTargets = 8
	maxTyping  = 12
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

	work := &refactor{of: s, from: from, facts: s.facts(from), at: trimmed(from.text, selected)}
	work.extract()
	work.inline()
	work.signature()
	work.arms()
	work.methods()
	work.move()

	return work.out
}

type refactor struct {
	of   *Snapshot
	from *source
	*facts

	out []Refactoring
	at  Span
}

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
func (r *refactor) selection() (int, int, bool) {
	first := r.facts.at(r.at.Start)
	last := r.facts.at(r.at.End) - 1

	if r.at.Start == r.at.End || first > last || r.start(first) != r.at.Start ||
		r.stop(last) != r.at.End {
		return 0, 0, false
	}

	depth := 0

	for pos := first; pos <= last; pos++ {
		switch r.is(pos) {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		}

		if depth < 0 {
			return 0, 0, false
		}
	}

	return first, last, depth == 0
}

var compound = []string{
	"..=", "<<=", ">>=", "==", "!=", "<=", ">=", "&&", "||", "<<", ">>", "..",
	"+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=",
}

// operator is the sign that starts at pos and how many lexemes it takes.
func (r *refactor) operator(pos int) (string, int) {
	for _, sign := range compound {
		width := len(sign)
		if pos+width <= len(r.all) && r.stop(pos+width-1)-r.start(pos) == width &&
			r.text[r.start(pos):r.stop(pos+width-1)] == sign {
			return sign, width
		}
	}

	return r.is(pos), 1
}

// operatorBefore is the sign that ends just before pos, and where it starts.
func (r *refactor) operatorBefore(pos int) (string, int) {
	for width := 3; width > 1; width-- {
		if sign, got := r.operator(pos - width); pos >= width && got == width {
			return sign, pos - width
		}
	}

	return r.is(pos - 1), pos - 1
}

func precedence(sign string) int {
	switch sign {
	case "as":
		return casting
	case "*", "/", "%":
		return 11
	case "+", "-":
		return 10
	case "<<", ">>":
		return 9
	case "&":
		return 8
	case "^":
		return 7
	case "|":
		return 6
	case "==", "!=", "<", ">", "<=", ">=":
		return 5
	case "&&":
		return 4
	case "||":
		return 3
	case "..", "..=":
		return 2
	case "=", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<=", ">>=":
		return 1
	default:
		return 0
	}
}

func (r *refactor) unaryAt(pos int) bool {
	if !slices.Contains([]string{"-", "!", "*", "&"}, r.is(pos)) {
		return false
	}

	before, _ := r.operatorBefore(pos)

	return pos == 0 || precedence(before) > 0 && before != ">" ||
		slices.Contains(
			[]string{"(", "[", "{", ",", ";", "=>", "return", "in", "if", "match", "while"},
			before,
		)
}

// loosest is how tightly the weakest operator of an expression binds, the operator, and where it
// is. It is false for what is no expression.
func (r *refactor) loosest(first, last int) (int, int, bool) {
	bound, split := atom, -1

	if slices.Contains(
		[]string{kwLet, "return", "break", "continue", ".", "?", ":", "->"},
		r.is(first),
	) {
		return 0, 0, false
	}

	if r.isWord(last) && slices.Contains([]string{"(", "::", "!"}, r.is(last+1)) &&
		r.is(last+2) != "=" ||
		r.adjoined(first, last) {
		return 0, 0, false
	}

	for pos := first; pos <= last; {
		sign, width := r.operator(pos)

		switch sign {
		case ";", ",", "=>", ":", "->":
			return 0, 0, false
		case "(", "[", "{":
			pos = r.after(pos)

			continue
		case "::":
			if r.is(pos+1) == "<" {
				pos = r.findTyped(pos+2, last+1, ">") + 1

				continue
			}
		}

		found := precedence(sign)
		if r.unaryAt(pos) {
			found = prefixed
		}

		if found > 0 && found <= bound {
			bound, split = found, pos
		}

		pos += width
	}

	return bound, split, precedence(r.is(last)) == 0
}

// adjoined tells whether two words or a block and a word stand side by side, which no single
// expression does.
func (r *refactor) adjoined(first, last int) bool {
	joins := []string{
		"as",
		"else",
		"if",
		"match",
		kwMut,
		"move",
		kwUnsafe,
		kwLet,
		"in",
		"return",
		"break",
	}

	for pos := first; pos < last; pos++ {
		next := r.is(pos + 1)
		if !r.isWord(pos+1) || r.is(pos) != "}" && slices.Contains(joins, next) {
			continue
		}

		if r.is(pos) == "}" && next != "else" && next != "as" ||
			r.isWord(pos) && !slices.Contains(joins, r.is(pos)) {
			return true
		}
	}

	return false
}

// around is how tightly what stands beside an expression holds it, and false where no
// expression can stand.
func (r *refactor) around(first, last int) (int, int, bool) {
	before, at := r.operatorBefore(first)
	left := precedence(before)

	switch {
	case first > 0 && r.unaryAt(at):
		left = prefixed
	case slices.Contains([]string{"(", "[", "{", ",", ";", "=>", "return", "in", "if", "match", "while", ""}, before):
		left = 0
	case before == ":" && r.literalBrace(r.openOf(first)):
		left = 0
	case left == 0:
		return 0, 0, false
	}

	after, _ := r.operator(last + 1)
	right := precedence(after)

	switch {
	case slices.Contains([]string{".", "(", "[", "?"}, after):
		right = postfix
	case slices.Contains([]string{")", "]", "}", ",", ";", "{", "=>", ""}, after):
		right = 0
	case right <= precedence("="):
		return 0, 0, false
	}

	return left, right, true
}

// literalBrace tells a brace of a struct literal from a block.
func (r *refactor) literalBrace(open int) bool {
	name := r.is(open - 1)
	first, _ := utf8.DecodeRuneInString(name)

	if !unicode.IsUpper(first) || r.is(open-2) == "->" {
		return false
	}

	closed := min(r.pair[open], len(r.all))

	return r.find(open+1, closed, ";") == closed && r.is(open+1) != kwLet &&
		slices.Contains([]string{":", ",", "}"}, r.is(open+2))
}

// wrapped is the text of an expression where it takes the place of the lexemes first to last.
func (r *refactor) wrapped(text string, bound, first, last int) string {
	before, at := r.operatorBefore(first)
	left := precedence(before)

	if first > 0 && r.unaryAt(at) {
		left = prefixed
	}

	after, _ := r.operator(last + 1)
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
		slices.Contains([]string{"else", "loop", kwUnsafe, "=>", "="}, r.is(open-1)) {
		return true
	}

	for pos := open - 1; pos >= 0; pos-- {
		switch r.is(pos) {
		case "if", "while", kwFor:
			return true
		case kwMatch, ";", "{", "}":
			return false
		}
	}

	return false
}

// statement is the place where the statement that holds pos starts, in the nearest block.
func (r *refactor) statement(pos int, body *Item) int {
	for at := pos - 1; at >= 0; at-- {
		switch r.is(at) {
		case ";":
			return at + 1
		case "}":
			newline := strings.Contains(r.text[r.stop(at):r.start(at+1)], "\n")
			if newline && (r.isWord(at+1) && r.is(at+1) != "else" || r.is(at+1) == "*") {
				return at + 1
			}

			at = min(r.pair[at], at)
		case ")", "]":
			at = min(r.pair[at], at)
		case "{":
			if r.blockBrace(at, body) {
				return at + 1
			}
		}
	}

	return 0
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
func reindent(text, from, to string) string {
	var inside []Span

	for _, one := range lex(text) {
		if one.class == literal {
			inside = append(inside, Span{Start: one.start, End: one.end})
		}
	}

	var out strings.Builder

	offset := 0

	for index, line := range strings.SplitAfter(text, "\n") {
		rest, cut := strings.CutPrefix(line, from)
		if index > 0 && cut && !within(inside, offset) && strings.TrimSpace(line) != "" {
			out.WriteString(to + rest)
		} else {
			out.WriteString(line)
		}

		offset += len(line)
	}

	return out.String()
}

// fresh is a name that no word of the file has.
func (r *refactor) fresh(base string) string {
	name := base

	for next := 2; slices.ContainsFunc(r.sites, func(one site) bool { return one.name() == name }); next++ {
		name = base + strconv.Itoa(next)
	}

	return name
}

var primitives = []string{
	"u8", "u16", "u32", "u64", "u128", "usize", "i8", "i16", "i32", "i64", "i128", "isize",
	"bool", "char", "f32", "f64",
}

// typeOf is the type of the expression between the two places as it is written, or empty.
func (r *refactor) typeOf(first, last, depth int) string {
	if depth > maxTyping || first > last || first < 0 || last >= len(r.all) {
		return ""
	}

	if first == last {
		return r.typeOfWord(first, depth)
	}

	bound, split, ok := r.loosest(first, last)

	switch {
	case !ok:
		return ""
	case r.is(first) == "(" && r.pair[first] == last:
		return r.typeOf(first+1, last-1, depth+1)
	case bound == prefixed && r.is(split) == "!":
		return r.typeOf(split+1, last, depth+1)
	case bound == casting && r.is(split) == "as":
		return r.text[r.start(split+1):r.stop(last)]
	case bound < atom && bound >= precedence("||") && bound <= precedence("<"):
		return "bool"
	case bound < atom && bound > precedence("|")-1:
		_, width := r.operator(split)
		if found := r.typeOf(first, split-1, depth+1); found != "" {
			return found
		}

		return r.typeOf(split+width, last, depth+1)
	default:
		return r.typeOfCall(first, last, depth)
	}
}

func (r *refactor) typeOfWord(pos, depth int) string {
	text := r.text[r.start(pos):r.stop(pos)]

	switch {
	case text == "true" || text == "false":
		return "bool"
	case strings.HasPrefix(text, "\""):
		return "&str"
	case strings.HasPrefix(text, "'"):
		return "char"
	case strings.HasPrefix(text, "b'"):
		return "u8"
	case text[0] >= '0' && text[0] <= '9':
		for _, suffix := range primitives {
			if strings.HasSuffix(text, suffix) {
				return suffix
			}
		}

		return ""
	}

	if index := r.local(text, r.start(pos)); index >= 0 {
		return r.typeOfBinding(index, depth+1)
	}

	return r.typeOfConst(text, r.start(pos))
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
	}

	return ""
}

func (r *refactor) typeOfCall(first, last, depth int) string {
	if r.is(last) == "}" {
		open := r.openOf(last)
		if r.literalBrace(open) && r.isWord(first) && first == open-1 {
			return r.is(first)
		}

		return ""
	}

	if r.is(last) != ")" {
		return ""
	}

	name := r.openOf(last) - 1
	if !r.isWord(name) {
		return ""
	}

	switch {
	case r.is(name) == "len" && r.is(name-1) == ".":
		return "usize"
	case r.is(name-1) == "." && (strings.HasPrefix(r.is(name), "saturating_") ||
		strings.HasPrefix(r.is(name), "wrapping_")):
		return r.typeOf(first, name-2, depth+1)
	}

	found := r.of.At(r.from.path, r.start(name))
	if len(found) != 1 || found[0].Item.Kind != Func {
		return ""
	}

	_, result := signatureOf(found[0].Item.Signature)
	if result != "" && strings.Contains(result, "Self") {
		result = strings.ReplaceAll(result, "Self", found[0].Item.Container)
	}

	return result
}

// signatureOf splits the written head of a function into its name with parameters and its result.
func signatureOf(signature string) (string, string) {
	all := lex(signature)
	depth := 0

	for _, one := range all {
		switch signature[one.start:one.end] {
		case "(":
			depth++
		case ")":
			depth--
		case "->":
			if depth == 0 {
				result := signature[one.end:]
				if at := strings.Index(result, " where "); at >= 0 {
					result = result[:at]
				}

				return signature[:one.start], strings.TrimSuffix(strings.TrimSpace(result), ";")
			}
		}
	}

	return signature, ""
}

// addUse is the edit that names a path at the top of a file, and removeUse is its opposite.
func addUse(from *source, name string) Rewrite {
	line := "use " + name + ";\n"
	uses := from.parsed().Uses

	for index := len(uses) - 1; index >= 0; index-- {
		if !uses[index].InContract && indentAt(from.text, uses[index].At.Start) == "" {
			end := strings.IndexByte(from.text[uses[index].At.Start:], '\n')
			if end >= 0 {
				at := uses[index].At.Start + end + 1

				return change(from, at, at, line)
			}
		}
	}

	at := headEnd(from.text)

	return change(from, at, at, line+"\n")
}

// removeUse takes the line of a use of one name away, with the blank line that only it needed.
func removeUse(from *source, at int) (Rewrite, bool) {
	start := lineStart(from.text, at)
	end := strings.IndexByte(from.text[at:], '\n')

	if end < 0 || !strings.HasPrefix(from.text[start:], "use ") ||
		strings.ContainsAny(from.text[start:at+end], "{*") {
		var none Rewrite

		return none, false
	}

	end += at + 1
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
	first, last, ok := r.selection()
	if !ok {
		return
	}

	body := r.body(r.at.Start)
	if body == nil {
		return
	}

	start := r.statement(first, body)
	if r.pattern(first, last) {
		return
	}

	if r.expression(first, last) && r.hoists(start, first, last) {
		r.variable(start, first, last)
		r.constant(first, last)
	}

	r.function(body, start, first, last)
}

// enclosing is the place of the bracket that is open around the lexeme, or -1.
func (r *refactor) enclosing(pos int) int {
	for at := pos - 1; at >= 0; at-- {
		switch r.is(at) {
		case ")", "]", "}":
			at = r.openOf(at)
		case "(", "[", "{":
			return at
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

	for pos := last + 1; pos < len(r.all); {
		switch sign, width := r.operator(pos); sign {
		case "=>":
			return true
		case ",", ";", "}", "{":
			pos = len(r.all)
		case "(", "[":
			pos = r.after(pos)
		default:
			pos += width
		}
	}

	for pos := first - 1; pos >= 0; pos-- {
		switch r.is(pos) {
		case kwLet:
			equals := r.findTyped(pos+1, len(r.all), "=", ";")

			return last < equals
		case ";", "{", "}":
			return false
		}
	}

	return false
}

// expression tells whether the lexemes are one whole expression where they stand.
func (r *refactor) expression(first, last int) bool {
	bound, _, ok := r.loosest(first, last)
	if !ok {
		return false
	}

	left, right, ok := r.around(first, last)
	if !ok || left >= bound || right > bound {
		return false
	}

	if first != last || !r.isWord(first) {
		return true
	}

	one := r.site(r.start(first))

	return one == nil && (r.is(first) == "true" || r.is(first) == "false")
}

// hoists tells whether an expression can be worked out ahead of its statement.
func (r *refactor) hoists(start, first, last int) bool {
	for pos := start; pos < first; pos++ {
		if sign, _ := r.operator(
			pos,
		); slices.Contains(
			[]string{"=>", "&&", "||", "|", "while", "else"},
			sign,
		) {
			return false
		}
	}

	whole := start == first && (r.is(last+1) == ";" || r.is(last+1) == "")

	return !whole && r.start(start) <= r.start(first) && r.boundBefore(first, last, r.start(start))
}

// boundBefore tells whether every local of the lexemes is known at the offset.
func (r *refactor) boundBefore(first, last, offset int) bool {
	for _, one := range r.sites {
		if one.bind >= 0 && one.tok >= first && one.tok <= last {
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

func (r *refactor) variable(start, first, last int) {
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
		case !r.isWord(pos), word == "true", word == "false", word == "as", r.is(pos-1) == "as":
		case strings.ToUpper(word) != word:
			return false
		case r.typeOfConst(word, r.start(pos)) == "":
			return false
		}
	}

	return true
}

func (r *refactor) constant(first, last int) {
	if !r.fixed(first, last) {
		return
	}

	written := r.typeOf(first, last, 0)
	if sign, _ := r.operatorBefore(first); sign == "=" {
		start := r.statement(first, r.body(r.at.Start))
		if colon := r.find(start, first, ":"); r.is(start) == kwLet && colon < first {
			written = r.text[r.start(colon+1):r.stop(first-2)]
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
		return next != "else" && next != "." && next != ";"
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
	params, outs []local
	result       string
	name         string
	method       string
	value        bool
	ends         bool
}

func (r *refactor) function(body *Item, start, first, last int) {
	whole := r.statements(start, first, last)
	if !whole && !r.expression(first, last) || r.holder(Trait, r.at.Start) != nil {
		return
	}

	for pos := first; pos <= last; pos++ {
		if slices.Contains([]string{"return", "?", "break", "continue", "await"}, r.is(pos)) {
			return
		}
	}

	made := &extraction{
		params: nil, outs: nil, result: "", name: r.fresh("extracted"), method: "",
		value: !whole, ends: r.is(last) == ";",
	}

	open := r.place(body.Body.Start)
	closed := min(r.pair[open], len(r.all))

	if whole && r.is(last) != ";" && last+1 < len(r.all) && r.is(last+1) == "}" {
		_, declared := signatureOf(body.Signature)
		made.value = r.is(last) != "}" || last+1 == closed && declared != ""
	}

	switch {
	case !made.value:
	case whole && last+1 == closed:
		_, made.result = signatureOf(body.Signature)
	case whole:
		made.result = r.typeOf(r.statement(last+1, body), last, 0)
		if made.result == "" {
			made.result = unknown
		}
	default:
		made.result = r.typeOf(first, last, 0)
		if made.result == "" {
			made.result = unknown
		}
	}

	r.takes(made, first, last)

	if !r.gives(made, first, last) {
		return
	}

	r.written(body, made, first, last)
}

// takes finds the locals that the lexemes read from around them.
func (r *refactor) takes(made *extraction, first, last int) {
	for index := range r.sites {
		one := &r.sites[index]
		if one.bind < 0 || one.tok < first || one.tok > last {
			continue
		}

		held := &r.binds[one.bind]
		if held.mode == generic || held.mode == ownSelf || held.at.Start >= r.start(first) {
			continue
		}

		place := slices.IndexFunc(
			made.params,
			func(one local) bool { return one.bind == r.sites[index].bind },
		)
		if place < 0 {
			written := r.typeOfBinding(one.bind, 0)
			if written == "" {
				written = unknown
			}

			made.params = append(made.params, local{
				name: held.name, written: written, pass: held.name, bind: one.bind,
				assigned: false, used: false,
			})
			place = len(made.params) - 1
		}

		if sign, _ := r.operator(one.tok + 1); precedence(sign) == precedence("=") {
			made.params[place].assigned = true
		}
	}

	for place := range made.params {
		r.passing(&made.params[place], first, last)
	}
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
		return held.bind == one.bind && held.tok >= first && held.tok <= last &&
			(r.is(held.tok+1) == "." || r.is(held.tok+1) == "[")
	})
	if changes && !slices.Contains(primitives, one.written) {
		one.written, one.pass = "&mut "+one.written, "&mut "+one.name
	}
}

// gives finds what the code behind the lines still needs from them.
func (r *refactor) gives(made *extraction, first, last int) bool {
	declared, assigned := 0, 0

	for index := range r.binds {
		held := &r.binds[index]
		if held.at.Start < r.start(first) || held.at.Start >= r.stop(last) ||
			!r.usedAfter(index, last) {
			continue
		}

		written := r.typeOfBinding(index, 0)
		if written == "" {
			written = unknown
		}

		made.outs = append(made.outs, local{
			name: held.name, written: written, pass: "", bind: index, assigned: false, used: true,
		})
		declared++
	}

	for _, one := range made.params {
		if one.assigned && one.used {
			made.outs = append(made.outs, one)
			assigned++
		}
	}

	return (declared == 0 || assigned == 0) && (!made.value || len(made.outs) == 0)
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
func (r *refactor) call(made *extraction, last int) string {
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

// conditions splits the conditions of the function the lines came from into those that the new
// one can be given and those that stay as words.
func (r *refactor) conditions(body *Item, made *extraction) ([]string, []string) {
	var given, told []string

	for _, clause := range body.Clauses {
		held := clause.Kind == "requires"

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
			given = append(given, text)
		} else {
			told = append(told, strings.Split(text, "\n")...)
		}
	}

	return given, told
}

// generics is the type parameters of the function that the new one needs too.
func (r *refactor) generics(body *Item, made *extraction) string {
	head, _ := signatureOf(body.Signature)
	open := strings.Index(head, "<")

	if open < 0 || open > strings.Index(head, "(") {
		return ""
	}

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

	named := head[open:min(closed+1, len(head))]
	types := made.result

	for _, one := range made.params {
		types += " " + one.written
	}

	for _, one := range lex(types) {
		if one.class == word && slices.ContainsFunc(lex(named), func(held lexeme) bool {
			return named[held.start:held.end] == types[one.start:one.end]
		}) {
			return named
		}
	}

	return ""
}

func (r *refactor) written(body *Item, made *extraction, first, last int) {
	self := r.receiver(body, made, first, last)
	params := make([]string, 0, len(made.params)+1)

	if self != "" {
		params = append(params, self)
	}

	for _, one := range made.params {
		name := one.name
		if one.assigned {
			name = "mut " + name
		}

		params = append(params, name+": "+one.written)
	}

	results, values := make([]string, 0, len(made.outs)), make([]string, 0, len(made.outs))

	for _, one := range made.outs {
		results, values = append(results, one.written), append(values, one.name)
	}

	if len(results) > 0 {
		made.result = tupled(results)
	}

	indent := indentAt(r.text, body.Whole.Start)
	inner := indent + indentStep
	from := indentAt(r.text, r.start(first))
	moved := reindent(r.text[r.start(first):r.stop(last)], from, inner)

	if len(values) > 0 {
		moved += "\n" + inner + tupled(values)
	}

	head := "fn " + made.name + r.generics(body, made) + "(" + strings.Join(params, ", ") + ")"
	if made.result != "" && made.result != unit {
		head += " -> " + made.result
	}

	var out strings.Builder

	out.WriteString("\n\n")

	given, told := r.conditions(body, made)
	if len(given)+len(told) > 0 {
		out.WriteString(indent + checkMe + ": conditions of " + body.Name + "\n")
	}

	for _, line := range told {
		out.WriteString(indent + "// " + strings.TrimSpace(line) + "\n")
	}

	out.WriteString(indent + head)

	for _, clause := range given {
		out.WriteString("\n" + inner + clause)
	}

	if len(given) > 0 {
		out.WriteString("\n" + indent + "{")
	} else {
		out.WriteString(" {")
	}

	out.WriteString("\n" + inner + moved + "\n" + indent + "}")

	title, notes := "Extract function", []string(nil)
	if strings.Contains(head, ": "+unknown) || strings.HasSuffix(head, "-> "+unknown) ||
		strings.Contains(made.result, unknown) {
		title = "Extract function (write the types for the _)"
		notes = []string{"write the types that rtly could not tell in place of _"}
	}

	r.offer(title, GroupExtract, []Rewrite{
		change(r.from, r.start(first), r.stop(last), r.call(made, last)),
		change(r.from, body.Whole.End, body.Whole.End, out.String()),
	}, notes...)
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
		if at := r.binds[index].at; at.Start <= r.at.Start && r.at.Start <= at.End {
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

	held := &r.binds[index]
	name := r.place(held.at.Start)

	if held.kind != Local || len(held.steps) > 0 || r.is(name-1) != kwLet {
		return true
	}

	equals := r.findTyped(name+1, len(r.all), "=", ";")
	semi := r.find(equals+1, len(r.all), ";")

	if r.is(equals) != "=" || r.is(semi) != ";" || equals+1 >= semi {
		return true
	}

	var uses []int

	for _, one := range r.sites {
		if one.bind == index && one.tok != name {
			uses = append(uses, one.tok)
		}
	}

	if len(uses) == 0 || !r.unchanged(equals+1, semi-1, uses) {
		return true
	}

	bound, _, ok := r.loosest(equals+1, semi-1)
	if !ok {
		bound = atom
	}

	value := r.text[r.start(equals+1):r.stop(semi-1)]
	removed := Span{Start: r.start(name - 1), End: r.stop(semi)}

	if lines := ownLines(r.text, removed); lines != removed {
		removed = lines
	} else {
		removed.End = r.start(semi + 1)
	}

	edits := []Rewrite{change(r.from, removed.Start, removed.End, "")}

	for _, use := range uses {
		text := r.wrapped(value, bound, use, use)
		if one := r.site(r.start(use)); one != nil && one.owner != nil && one.role == plain {
			text = held.name + ": " + value
		}

		edits = append(edits, change(r.from, r.start(use), r.stop(use), text))
	}

	var notes []string

	title := "Inline variable `" + held.name + "`"
	if len(uses) > 1 && (strings.Contains(value, "(") || strings.Contains(value, "?")) {
		title += " (its value is then worked out at every use)"
		notes = []string{"the value is now worked out at every use"}
	}

	r.offer(title, GroupInline, edits, notes...)

	return true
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
		sign, _ := r.operator(one.tok + 1)
		if one.bind != index || one.tok <= last || precedence(sign) != precedence("=") {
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
		if !slices.Contains([]string{kwFor, "while", "loop"}, r.is(pos)) {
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

	value := home.text[home.start(equals+1):home.stop(semi-1)]

	bound, _, ok := home.loosest(equals+1, semi-1)
	if !ok {
		bound = atom
	}

	lines := ownLines(home.text, Span{Start: documented(home.text, whole.Start), End: whole.End})
	if strings.HasPrefix(home.text[lines.End:], "\n") {
		lines.End++
	} else if strings.HasSuffix(home.text[:lines.Start], "\n\n") {
		lines.Start--
	}

	edits := []Rewrite{change(home.from, lines.Start, lines.End, "")}
	named := slices.ContainsFunc(lex(value), func(one lexeme) bool { return one.class == word })

	for _, ref := range r.of.References(*found) {
		there := r.reading(ref.File)
		if there == nil || ref.InProof || ref.InContract || named && there.from != home.from {
			return
		}

		if use, ok := there.useAt(ref.At.Start); ok {
			edit, removed := removeUse(there.from, use.At.Start)
			if !removed {
				return
			}

			edits = append(edits, edit)

			continue
		}

		first, last, ok := there.pathOf(ref.At.Start)
		if !ok {
			return
		}

		edits = append(edits, change(there.from, there.start(first), there.stop(last),
			there.wrapped(value, bound, first, last)))
	}

	r.offer("Inline constant `"+found.Item.Name+"`", GroupInline, edits)
}

// named2 is the places of the path that ends in the name at the offset.
func (r *refactor) pathOf(offset int) (int, int, bool) {
	one := r.site(offset)
	if one == nil {
		return 0, 0, false
	}

	first := one.tok
	for r.is(first-1) == "::" && r.isWord(first-2) {
		first -= 2
	}

	return first, one.tok, true
}

// inlined is a function about to be put where it is called.
type inlined struct {
	home        *refactor
	item        *Item
	params      []local
	self        bool
	open, close int
	// tail is the place of the last expression of the body, or close.
	tail  int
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

	for pos := open + 1; pos < out.close; pos++ {
		if home.is(pos) == "return" || home.is(pos) == "?" || home.is(pos) == item.Name {
			return nil, false
		}
	}

	for index := range home.binds {
		held := &home.binds[index]
		if held.kind != Param || held.mode == generic || held.at.Start < item.At.Start ||
			held.at.Start >= item.Body.Start {
			continue
		}

		if held.mode == ownSelf {
			out.self = true

			continue
		}

		if held.mode != annotated || len(held.steps) > 0 {
			return nil, false
		}

		out.params = append(out.params, local{
			name: held.name, written: home.typeOfBinding(index, 0), pass: "", bind: index,
			assigned: false, used: false,
		})
	}

	slices.SortFunc(out.params, func(one, other local) int {
		return home.binds[one.bind].at.Start - home.binds[other.bind].at.Start
	})

	out.tail = out.close
	if open+1 < out.close && home.is(out.close-1) != ";" {
		out.tail = home.statement(out.close, item)
	}

	out.plain = home.find(open+1, out.close, ";") == out.close && home.is(open+1) != kwLet

	return out, true
}

// arguments is the places of the first and last lexeme of each part between the commas.
func (r *refactor) arguments(open int, typed bool) [][2]int {
	closed := min(r.pair[open], len(r.all))

	var out [][2]int

	for pos := open + 1; pos < closed; {
		from := pos
		if r.is(from) == kwMove {
			from++
		}

		if sign, _ := r.operator(from); sign == "|" {
			from = r.find(from+1, closed, "|") + 1
		}

		var next int
		if typed {
			next = r.findTyped(from, closed, ",")
		} else {
			next = r.comma(from, closed)
		}

		out = append(out, [2]int{pos, next - 1})
		pos = next + 1
	}

	return out
}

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
		pos = r.findTyped(pos+2, len(r.all), ">") + 1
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
	swap := func(index int, name, value string) {
		for _, one := range home.sites {
			if one.bind == index && one.tok > made.open || name == kwSelf && one.name() == kwSelf &&
				one.tok > made.open && one.tok < made.close {
				text := value
				if one.owner != nil && one.role == plain && name != kwSelf {
					text = name + ": " + value
				}

				swaps = append(swaps, change(home.from, one.at.Start, one.at.End, text))
			}
		}
	}

	if self != "" && self != kwSelf {
		swap(-2, kwSelf, self)
	}

	for place, one := range made.params {
		first, last := args[place][0], args[place][1]
		value := r.text[r.start(first):r.stop(last)]

		switch {
		case value == one.name, value == "&"+one.name, value == "&mut "+one.name:
		case first == last:
			swap(one.bind, one.name, value)
		case made.plain:
			bound, _, ok := r.loosest(first, last)
			if !ok || home.uses(one.bind) > 1 {
				return nil, nil, false
			}

			if bound < atom {
				value = "(" + value + ")"
			}

			swap(one.bind, one.name, value)
		default:
			name := one.name
			if home.mutable(one.bind) {
				name = "mut " + name
			}

			if one.written != "" {
				name += ": " + one.written
			}

			lets = append(lets, "let "+name+" = "+value+";")
		}
	}

	return swaps, lets, true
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

	var out strings.Builder

	done := start

	for _, one := range swaps {
		if one.At.Start >= done && one.At.End <= end {
			out.WriteString(text[done:one.At.Start])
			out.WriteString(one.Text)
			done = one.At.End
		}
	}

	out.WriteString(text[done:max(done, end)])

	return strings.Trim(out.String(), " \t\r\n")
}

// putAt is the edit that puts the function where one call of it stands.
func (r *refactor) putAt(made *inlined, name int) (Rewrite, bool) {
	var none Rewrite

	open := r.called(name)
	if open < 0 {
		return none, false
	}

	start, self := name, ""

	for r.is(start-1) == "::" && r.isWord(start-2) {
		start -= 2
	}

	if r.is(start-1) == "." {
		if !made.self || !r.isWord(start-2) || r.is(start-3) == "." || r.is(start-3) == "::" {
			return none, false
		}

		self = r.is(start - 2)
		start -= 2
	} else if made.self {
		return none, false
	}

	args := r.arguments(open, false)
	if len(args) != len(made.params) {
		return none, false
	}

	swaps, lets, ok := r.passed(made, args, self)
	if !ok {
		return none, false
	}

	closed := r.pair[open]
	if made.plain {
		return r.expressed(made, swaps, start, closed)
	}

	return r.spliced(made, swaps, lets, start, closed)
}

// expressed puts a body of one expression in the place of a call.
func (r *refactor) expressed(made *inlined, swaps []Rewrite, start, closed int) (Rewrite, bool) {
	var none Rewrite

	home := made.home
	if made.open+1 >= made.close {
		return none, false
	}

	bound, _, ok := home.loosest(made.open+1, made.close-1)
	if !ok {
		bound = atom
	}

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

	home, end := made.home, closed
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

	parts := slices.Clone(lets)
	if stmts != "" {
		parts = append(parts, stmts)
	}

	switch {
	case from == start:
		if semi {
			end++

			if tail != "" {
				tail += ";"
			}
		}

		if tail != "" {
			parts = append(parts, tail)
		}
	case r.is(start-1) == "=" && semi && tail != "":
		lhs := strings.TrimSpace(r.text[r.start(from):r.start(start-1)])
		bare := strings.TrimPrefix(strings.TrimPrefix(lhs, "let "), "mut ")
		end++

		if tail != bare {
			parts = append(parts, lhs+" = "+tail+";")
		}

		start = from
	default:
		return none, false
	}

	inner := indentAt(home.text, home.start(made.open+1))
	text := reindent(strings.Join(parts, "\n"+inner), inner, indentAt(r.text, r.start(start)))
	span := Span{Start: r.start(start), End: r.stop(end)}

	if text == "" {
		span = ownLines(r.text, span)
	}

	return change(r.from, span.Start, span.End, text), true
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

	var edits []Rewrite

	calls, elsewhere := 0, false

	for _, ref := range r.of.References(*found) {
		there := r.reading(ref.File)
		if there == nil || ref.InProof || ref.InContract {
			return
		}

		if use, ok := there.useAt(ref.At.Start); ok {
			if edit, removed := removeUse(there.from, use.At.Start); removed && !made.item.Public {
				edits = append(edits, edit)
			}

			continue
		}

		one := there.site(ref.At.Start)
		if one == nil {
			return
		}

		edit, ok := there.putAt(made, one.tok)
		if !ok {
			return
		}

		edits = append(edits, edit)
		elsewhere = elsewhere || there.from != made.home.from
		calls++
	}

	if calls == 0 {
		return
	}

	var notes []string

	title := "Inline function `" + found.Item.Name + "`"
	if len(made.item.Clauses) > 0 {
		title += " (its conditions are dropped)"
		notes = []string{"the conditions of " + found.Item.Name + " are no longer stated"}
	}

	if elsewhere && !r.portable(made) {
		notes = append(notes, "check that the names of the body are in scope at every call")
	}

	if made.item.Public {
		notes = append(notes, found.Item.Name+" is public and stays declared")
	} else {
		removed := removedBlock(made.home.text, made.item.Whole)
		edits = append(edits, change(made.home.from, removed.Start, removed.End, ""))
	}

	r.offer(title, GroupInline, edits, notes...)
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

	out := listed{of: r, parts: r.arguments(open, true), open: open, self: 0}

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
	var none Target

	if index := r.bindingAt(); index >= 0 {
		held := &r.binds[index]
		if held.kind != Param || held.mode != annotated && held.mode != ownSelf {
			return none, 0, false
		}

		for place := range r.file.Items {
			item := &r.file.Items[place]
			if item.Kind != Func || held.at.Start < item.At.End ||
				held.at.Start >= item.Body.Start {
				continue
			}

			list, ok := r.parameters(r.place(item.At.Start))
			if !ok {
				return none, 0, false
			}

			at := slices.IndexFunc(list.parts, func(part [2]int) bool {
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

			return found, at, at >= list.self
		}

		return none, 0, false
	}

	found, ok := r.target(Func)

	return found, -1, ok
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
	var render func(file string, span Span) string

	outer := func(file string, span *Span) []*piece {
		var out []*piece

		for index := range pieces {
			one := &pieces[index]
			if one.File != file ||
				span != nil && (one.At.Start < span.Start || one.At.End > span.End ||
					one.At == *span) {
				continue
			}

			if !slices.ContainsFunc(pieces, func(other piece) bool {
				return other.holds(one) &&
					(span == nil || span.Start <= other.At.Start && other.At.End <= span.End &&
						other.At != *span)
			}) {
				out = append(out, one)
			}
		}

		slices.SortStableFunc(
			out,
			func(one, other *piece) int { return one.At.Start - other.At.Start },
		)

		return out
	}
	written := func(one *piece) string {
		if one.take.End > one.take.Start {
			return render(one.File, one.take)
		}

		return one.Text
	}
	render = func(file string, span Span) string {
		var made strings.Builder

		text, done := texts(file), span.Start

		for _, one := range outer(file, &span) {
			made.WriteString(text[done:one.At.Start])
			made.WriteString(written(one))
			done = one.At.End
		}

		made.WriteString(text[done:span.End])

		return made.String()
	}

	var out []Rewrite

	files := []string{}
	for index := range pieces {
		if !slices.Contains(files, pieces[index].File) {
			files = append(files, pieces[index].File)
		}
	}

	for _, file := range files {
		for _, one := range outer(file, nil) {
			edit := one.Rewrite
			edit.Text = written(one)
			out = append(out, edit)
		}
	}

	return out
}

func swapParts(left, right int) comb {
	return func(of *refactor, _ int, parts [][2]int, skip int) []piece {
		one, other := parts[left-skip], parts[right-skip]
		span := func(part [2]int) Span { return Span{Start: of.start(part[0]), End: of.stop(part[1])} }

		return []piece{
			{Rewrite: change(of.from, of.start(one[0]), of.stop(one[1]), ""), take: span(other)},
			{Rewrite: change(of.from, of.start(other[0]), of.stop(other[1]), ""), take: span(one)},
		}
	}
}

func dropPart(index int) comb {
	return func(of *refactor, open int, parts [][2]int, skip int) []piece {
		at := index - skip

		var start, end int

		switch {
		case at+1 < len(parts):
			start, end = of.start(parts[at][0]), of.start(parts[at+1][0])
		case at > 0:
			start, end = of.stop(parts[at-1][1]), of.stop(parts[at][1])
		default:
			start, end = of.stop(open), of.start(of.pair[open])
		}

		return []piece{plainly(change(of.from, start, end, ""))}
	}
}

func addPart(text string) comb {
	return func(of *refactor, open int, parts [][2]int, _ int) []piece {
		at, added := of.stop(open), text
		if len(parts) > 0 {
			at, added = of.stop(parts[len(parts)-1][1]), ", "+text
		}

		return []piece{plainly(change(of.from, at, at, added))}
	}
}

// resigned is one change of a signature, over the declarations that share it and their calls.
type resigned struct {
	edits []piece
	notes []string
	seen  map[declaration]bool
}

func (r *refactor) resign(found *Target, count int, declared, made comb) ([]Rewrite, []string) {
	out := &resigned{edits: nil, notes: nil, seen: map[declaration]bool{}}

	for _, one := range r.of.kin([]Target{*found}) {
		home := r.reading(one.File)
		if home == nil {
			return nil, nil
		}

		list, ok := home.parameters(home.place(one.Item.At.Start))
		if !ok || len(list.parts) != count {
			return nil, nil
		}

		if !out.seen[declaration{file: home.from.path, at: home.start(list.open)}] {
			out.seen[declaration{file: home.from.path, at: home.start(list.open)}] = true
			out.edits = append(out.edits, declared(home, list.open, list.parts, 0)...)
		}

		for _, ref := range r.of.References(one) {
			if !r.resignCall(out, ref, &list, count, made) {
				return nil, nil
			}
		}
	}

	return joined(out.edits, func(file string) string { return r.reading(file).text }), out.notes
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

	skip := 0
	if there.is(one.tok-1) == "." {
		skip = list.self
	}

	args := there.arguments(open, false)
	if len(args) != count-skip {
		return false
	}

	out.edits = append(out.edits, made(there, open, args, skip)...)

	return true
}

func (o *resigned) note(text string) {
	if !slices.Contains(o.notes, text) {
		o.notes = append(o.notes, text)
	}
}

func (r *refactor) signature() {
	found, at, ok := r.declaration()
	if !ok {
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
	offer := func(title string, declared, made comb) {
		edits, notes := r.resign(&found, count, declared, made)
		r.offer(title, GroupRewrite, edits, notes...)
	}

	if at < 0 {
		offer("Add a parameter to `"+found.Item.Name+"`", addPart("added: "+unit), addPart(unit))

		return
	}

	name := home.parameterName(list.parts[at])

	if at > list.self {
		offer("Move parameter `"+name+"` left", swapParts(at-1, at), swapParts(at-1, at))
	}

	if at+1 < count {
		offer("Move parameter `"+name+"` right", swapParts(at, at+1), swapParts(at, at+1))
	}

	if !home.needed(&found.Item, name) {
		offer("Remove parameter `"+name+"`", dropPart(at), dropPart(at))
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
	open, head := -1, -1

	for pos := range r.all {
		if r.is(pos) != kwMatch {
			continue
		}

		brace := r.find(pos+1, len(r.all), "{")
		if r.is(brace) == "{" && r.start(pos) <= r.at.Start && r.at.Start <= r.stop(r.pair[brace]) {
			open, head = brace, pos
		}
	}

	if open < 0 || r.pair[open] >= len(r.all) {
		return
	}

	patterns, prefix, covered := r.patterns(open)
	if covered == nil {
		return
	}

	variants, name := r.variants(head, open, patterns)
	if prefix == "" {
		prefix = name
	}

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

	if len(missing) > 0 {
		r.offer("Add the missing match arms", GroupRewrite, r.closing(open, missing),
			"write what each new arm gives")
	}
}

// patterns reads the arms of a match: the place of the first path, what stands before its
// variant, and the variants covered. The variants are nil where an arm takes everything.
func (r *refactor) patterns(open int) (int, string, []string) {
	closed := r.pair[open]
	first, prefix, covered := -1, "", []string{}

	for arm := open + 1; arm < closed; {
		arrow := r.find(arm, closed, "=>")
		if arrow >= closed {
			break
		}

		guard := r.find(arm, arrow, "if")

		for pos := arm; pos < guard; pos = r.find(pos, guard, "|") + 1 {
			if r.is(pos) == "|" {
				continue
			}

			end := pos
			for r.is(end+1) == "::" && r.isWord(end+2) {
				end += 2
			}

			name := r.is(end)
			initial, _ := utf8.DecodeRuneInString(name)
			binds := end == pos && (name == "_" || r.isWord(pos) && !unicode.IsUpper(initial))

			switch {
			case guard < arrow:
			case binds:
				return -1, "", nil
			default:
				covered = append(covered, name)
			}

			if first < 0 && r.isWord(end) && unicode.IsUpper(initial) {
				first = end

				if end > pos {
					prefix = r.text[r.start(pos):r.stop(end-2)]
				}
			}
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

	return first, prefix, covered
}

// variant is a case of an enum and the pattern for what it holds.
type variant struct{ name, holds string }

// variants is the cases of what the match takes apart, and the name of their enum.
func (r *refactor) variants(head, open, pattern int) ([]variant, string) {
	var enum *Target

	if held := r.of.reader(r.from).value(head+1, open); held != nil && held.item != nil &&
		held.item.Item.Kind == Enum {
		enum = held.item
	}

	if enum == nil && pattern >= 0 {
		switch r.is(pattern) {
		case "Some", "None":
			return []variant{{name: "Some", holds: "(_)"}, {name: "None", holds: ""}}, ""
		case "Ok", "Err":
			return []variant{{name: "Ok", holds: "(_)"}, {name: "Err", holds: "(_)"}}, ""
		}

		found := r.of.At(r.from.path, r.start(pattern))
		if len(found) != 1 || found[0].Item.Kind != Variant {
			return nil, ""
		}

		enum = r.enumOf(&found[0])
	}

	if enum == nil {
		return nil, ""
	}

	home := r.reading(enum.File)
	if home == nil {
		return nil, ""
	}

	var out []variant

	for index := range home.file.Items {
		item := &home.file.Items[index]
		if item.Kind != Variant || item.At.Start < enum.Item.Body.Start ||
			item.At.End > enum.Item.Body.End {
			continue
		}

		one := variant{name: item.Name, holds: ""}
		pos := home.place(item.At.Start)

		switch home.is(pos + 1) {
		case "(":
			fields := len(home.arguments(pos+1, true))
			one.holds = "(" + strings.TrimSuffix(strings.Repeat("_, ", fields), ", ") + ")"
		case "{":
			one.holds = " { .. }"
		}

		out = append(out, one)
	}

	return out, enum.Item.Name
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
	at := lineStart(r.text, r.start(closed))
	added := ""

	for _, line := range lines {
		added += indent + indentStep + strings.ReplaceAll(line, "\n", "\n"+indent+indentStep) + "\n"
	}

	var edits []Rewrite

	if strings.TrimSpace(r.text[at:r.start(closed)]) != "" {
		at, added = r.start(closed), "\n"+added+indent
	}

	if last := r.is(closed - 1); closed-1 > open && last != "," && last != "}" {
		edits = append(edits, change(r.from, r.stop(closed-1), r.stop(closed-1), ","))
	}

	return append(edits, change(r.from, at, at, added))
}

// methods offers the methods of a trait that an impl does not have.
func (r *refactor) methods() {
	var impl *Item

	for index := range r.file.Items {
		item := &r.file.Items[index]
		if item.Kind == Impl && item.Whole.Start <= r.at.Start && r.at.Start <= item.Whole.End {
			impl = item
		}
	}

	if impl == nil || impl.Body.End == 0 {
		return
	}

	open := r.place(impl.Body.Start)

	word := r.findTyped(r.place(impl.Whole.Start), open, kwFor)
	if r.is(word) != kwFor {
		return
	}

	word--
	for depth := 0; word > 0 && (depth > 0 || r.is(word) == ">"); word-- {
		switch r.is(word) {
		case ">":
			depth++
		case "<":
			depth--
		}
	}

	found := r.of.At(r.from.path, r.start(word))
	if len(found) != 1 || found[0].Item.Kind != Trait {
		return
	}

	missing := r.lacking(&found[0], impl)
	if len(missing) == 0 {
		return
	}

	closed := r.pair[open]
	added := strings.Join(missing, "\n\n")
	indent := indentAt(r.text, r.start(open))
	added = indent + indentStep + reindent(added, "", indent+indentStep) + "\n"

	at := lineStart(r.text, r.start(closed))
	if strings.TrimSpace(r.text[at:r.start(closed)]) != "" {
		at, added = r.start(closed), "\n"+added+indent
	} else if closed > open+1 {
		added = "\n" + added
	}

	r.offer("Add the missing methods of "+found[0].Item.Name, GroupRewrite,
		[]Rewrite{change(r.from, at, at, added)}, "write the body of each new method")
}

// lacking is a method for each one that the trait asks for and the impl does not have.
func (r *refactor) lacking(trait *Target, impl *Item) []string {
	home := r.reading(trait.File)
	if home == nil {
		return nil
	}

	held := map[string]bool{}

	for index := range r.file.Items {
		item := &r.file.Items[index]
		if item.Kind == Func && item.At.Start > impl.Body.Start && item.At.End < impl.Body.End {
			held[item.Name] = true
		}
	}

	var out []string

	for index := range home.file.Items {
		item := &home.file.Items[index]
		if item.Kind != Func || item.At.Start < trait.Item.Body.Start ||
			item.At.End > trait.Item.Body.End ||
			item.Body.End > 0 ||
			held[item.Name] {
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

var movable = []Kind{Func, Struct, Enum, Const, Trait}

// crateDir is the folder that the root of the crate of a file is in.
func crateDir(name string) string {
	if at := strings.LastIndex("/"+name, "/src/"); at >= 0 {
		return ("/" + name)[1 : at+len("/src/")]
	}

	return path.Dir(name) + "/"
}

func (r *refactor) move() {
	var item *Item

	for index := range r.file.Items {
		one := &r.file.Items[index]
		if one.At.Start <= r.at.Start && r.at.Start <= one.At.End &&
			slices.Contains(movable, one.Kind) {
			item = one
		}
	}

	if item == nil || item.Test || item.Container != "" || item.Name == "main" {
		return
	}

	crate := crateDir(r.from.path)
	offered := 0

	for _, name := range r.of.paths() {
		if name == r.from.path || crateDir(name) != crate || offered == maxTargets {
			continue
		}

		to := r.reading(name)
		if to == nil || to.from == r.from ||
			slices.ContainsFunc(to.file.Items, func(one Item) bool {
				return one.Container == "" && one.Name == item.Name && one.Kind != Impl
			}) {
			continue
		}

		offered++

		r.moveTo(item, to)
	}
}

// shifting is one item on its way to another module.
type shifting struct {
	from, to *refactor
	item     *Item
	edits    []Rewrite
	notes    []string
	block    Span
	// added are the paths that the new home already gets a use for.
	added []string
}

func inCrate(module, name string) string {
	if module == "" {
		return kwCrate + "::" + name
	}

	return kwCrate + "::" + module + "::" + name
}

func (r *refactor) moveTo(item *Item, to *refactor) {
	start := lineStart(r.text, documented(r.text, item.Whole.Start))
	end := len(r.text)

	if at := strings.IndexByte(r.text[item.Whole.End:], '\n'); at >= 0 {
		end = item.Whole.End + at + 1
	}

	made := &shifting{
		from: r, to: to, item: item, edits: nil, notes: nil,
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
	}

	text := strings.TrimRight(r.text[made.block.Start:made.block.End], "\n") + "\n"
	if !item.Public && slices.Contains(made.notes, "private") {
		made.notes = slices.DeleteFunc(
			made.notes,
			func(one string) bool { return one == "private" },
		)
		text = made.visible(text)
		made.notes = append(
			made.notes,
			item.Name+" is now pub(crate), so that other modules still reach it",
		)
	}

	made.notes = slices.DeleteFunc(made.notes, func(one string) bool { return one == "private" })

	gap := "\n"

	switch {
	case to.text == "":
		gap = ""
	case !strings.HasSuffix(to.text, "\n"):
		gap = "\n\n"
	}

	made.edits = append(made.edits,
		change(r.from, removed.Start, removed.End, ""),
		change(to.from, len(to.text), len(to.text), gap+text))

	name := "module `" + to.from.module + "`"
	if to.from.module == "" {
		name = "the crate root"
	}

	r.offer("Move `"+item.Name+"` to "+name, GroupMove, made.edits, made.notes...)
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

	at := m.from.start(pos) - m.block.Start

	return text[:at] + "pub(crate) " + text[at:]
}

func (m *shifting) inside(
	offset int,
) bool {
	return m.block.Start <= offset && offset < m.block.End
}

// uses settles what the item names: the new home has to reach it too.
func (m *shifting) uses() {
	home := m.from
	needed := map[string]bool{}

	for index := range home.sites {
		one := &home.sites[index]
		if !m.inside(one.at.Start) || one.bind >= 0 || one.role != plain ||
			one.at.Start == m.item.At.Start {
			continue
		}

		head := one.parts[0]
		if at := slices.IndexFunc(
			home.file.Uses,
			func(use Use) bool { return use.Name == head },
		); at >= 0 {
			m.carry(&home.file.Uses[at])

			continue
		}

		if len(one.parts) > 1 || head == m.item.Name {
			continue
		}

		found := m.from.of.At(home.from.path, one.at.Start)
		if len(found) != 1 || found[0].File != home.from.path || found[0].Item.Container != "" ||
			needed[head] || m.inside(found[0].Item.At.Start) {
			continue
		}

		needed[head] = true
		m.need(inCrate(home.from.module, head))

		if !found[0].Item.Public {
			m.note(head + " is private to its module: make it visible to " + m.item.Name)
		}
	}
}

// need gives the new home a use, unless it has it.
func (m *shifting) need(name string) {
	if slices.Contains(m.added, name) ||
		slices.ContainsFunc(m.to.file.Uses, func(use Use) bool { return use.Path == name }) {
		return
	}

	m.added = append(m.added, name)
	edit := addUse(m.to.from, name)

	if at := slices.IndexFunc(m.edits, func(one Rewrite) bool {
		return one.File == edit.File && one.At == edit.At
	}); at >= 0 {
		m.edits[at].Text = "use " + name + ";\n" + m.edits[at].Text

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
	path := inCrate(m.to.from.module, m.item.Name)
	fromSource := false

	for _, ref := range m.from.of.References(found) {
		there := m.from.reading(ref.File)
		if there == nil || ref.InProof || ref.InContract {
			m.note("a condition or a proof names " + m.item.Name + ": check its path")

			continue
		}

		if there.from == m.from.from && m.inside(ref.At.Start) {
			continue
		}

		if there.from != m.to.from {
			m.note("private")
		}

		if use, ok := there.useAt(ref.At.Start); ok {
			if !m.reuse(there, &use, path) {
				return false
			}

			continue
		}

		first, last, ok := there.pathOf(ref.At.Start)
		if !ok {
			return false
		}

		switch {
		case first != last:
			m.edits = append(
				m.edits,
				change(there.from, there.start(first), there.stop(last), path),
			)
		case there.from == m.from.from:
			fromSource = true
		}
	}

	if fromSource &&
		!slices.ContainsFunc(m.from.file.Uses, func(use Use) bool { return use.Path == path }) {
		m.edits = append(m.edits, addUse(m.from.from, path))
	}

	return true
}

// reuse rewrites the use of the item in one file.
func (m *shifting) reuse(there *refactor, use *Use, path string) bool {
	if there.from == m.to.from {
		edit, ok := removeUse(there.from, use.At.Start)
		if ok {
			m.edits = append(m.edits, edit)
		}

		return ok
	}

	first, last, ok := there.pathOf(use.At.Start)
	if !ok || there.is(first-1) == "{" || there.is(first-1) == "," || there.is(first-1) == "::" {
		return false
	}

	m.edits = append(m.edits, change(there.from, there.start(first), there.stop(last), path))

	return true
}
