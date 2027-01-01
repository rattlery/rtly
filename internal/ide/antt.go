package ide

import (
	"crypto/sha256"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	anttNow      = "now"
	anttLoop     = "loop-"
	anttIterator = "-iterator"
	anttGiven    = "-given"
)

// block is one declaration of an AnTT file: a line that starts at the margin and the lines
// indented below it.
type block struct{ first, last int }

func readAnTT(out *File) *File {
	out.Lang = AnTT
	read := anttWords(out.Text)
	declared := map[string]int{}

	for _, one := range read.blocks() {
		read.declaration(out, one, declared)
	}

	return out
}

// level is the universe level that a block of loop invariants is stated at.
const level = "𝓁"

// levelBinder declares the level for a block, or is "" where the file's header already does.
func levelBinder(text string) string {
	if headerDeclares(text, level) {
		return ""
	}

	return "{" + level + "} "
}

// headerDeclares is whether the braces of the file's mod header declare the name.
func headerDeclares(text, name string) bool {
	read := anttWords(text)

	for _, one := range read.blocks() {
		if read.is(one.first) != kwMod {
			continue
		}

		inside := false

		for pos := one.first; pos < read.find(one.first, one.last, kwWhere); pos++ {
			switch read.is(pos) {
			case "{":
				inside = true
			case "}", ":":
				inside = false
			case name:
				if inside {
					return true
				}
			default:
			}
		}
	}

	return false
}

func anttLex(text string) []lexeme {
	var out []lexeme

	for pos := 0; pos < len(text); {
		if strings.IndexByte(" \t\r\n\f", text[pos]) >= 0 {
			pos++

			continue
		}

		made := anttNext(text[pos:])
		made.start, made.end = pos, pos+made.end
		out = append(out, made)
		pos = made.end
	}

	return out
}

func anttNext(text string) lexeme {
	switch {
	case strings.HasPrefix(text, "--"):
		return anttLineComment(text)
	case strings.HasPrefix(text, "{-"):
		return anttBlockComment(text)
	case text[0] == '"':
		size, open := stringSize(text)

		return lexeme{start: 0, end: size, class: literal, open: open}
	case unicode.IsDigit(rune(text[0])):
		return lexeme{start: 0, end: wordSize(text), class: literal, open: false}
	default:
		return anttWord(text)
	}
}

func anttLineComment(text string) lexeme {
	size := strings.IndexByte(text, '\n')
	if size < 0 {
		size = len(text)
	}

	return lexeme{start: 0, end: size, class: comment, open: false}
}

func anttBlockComment(text string) lexeme {
	size := strings.Index(text, "-}")
	if size < 0 {
		return lexeme{start: 0, end: len(text), class: comment, open: true}
	}

	return lexeme{start: 0, end: size + len("-}"), class: comment, open: false}
}

// anttWord is a name, or else one sign.
func anttWord(text string) lexeme {
	first, size := utf8.DecodeRuneInString(text)
	if first != '_' && !unicode.IsLetter(first) {
		return lexeme{start: 0, end: size, class: sign, open: false}
	}

	for size < len(text) {
		next, width := utf8.DecodeRuneInString(text[size:])
		if !anttInWord(next) {
			break
		}

		size += width
	}

	return lexeme{start: 0, end: size, class: word, open: false}
}

func anttInWord(next rune) bool {
	return unicode.IsLetter(next) || unicode.IsDigit(next) || strings.ContainsRune("_-?'!", next)
}

func anttWords(text string) *words {
	out := &words{
		text: text,
		pair: nil,
		all: slices.DeleteFunc(
			anttLex(text),
			func(one lexeme) bool { return one.class == comment },
		),
	}
	out.pairUp()

	return out
}

const (
	kwData    = "data"
	kwAxiom   = "axiom"
	kwRuleset = "ruleset"
)

// anttKeyword is true of the words that the compiler's grammar reserves, and of from.
func anttKeyword(name string) bool {
	return slices.Contains([]string{
		kwData, recordWord, kwWhere, "module", "mutual", "deriving", kwUse, kwMod, kwPub,
		"package", "unfoldable", "abbrev", kwAxiom, "unfold", "open", "unfolding", kwRuleset,
		kwLet, "in", "do", "elim", "as", "infix", "infixl", "infixr", "Type", "𝕀", "𝔽", "coe",
		"fcoe", "tcoe", "hcom", "com", "λ", "_", kwFrom,
	}, name)
}

// anttModifier is true of the words that may stand in front of a declared name.
func anttModifier(name string) bool {
	return slices.Contains([]string{
		kwPub, "unfoldable", "abbrev", kwAxiom, "pattern", "instance", kwData, recordWord,
		kwRuleset, "mutual", "theorem", kwLemma, "private", "opaque", "abstract", "def",
	}, name)
}

// anttConstructor is true of the words that stand in a pattern without binding anything.
func anttConstructor(name string) bool {
	first, _ := utf8.DecodeRuneInString(name)

	return unicode.IsUpper(first) || slices.Contains(
		[]string{
			kwTrue,
			kwFalse,
			"zero",
			"suc",
			"nil",
			"cons",
			"refl",
			"inl",
			"inr",
			"pos",
			"neg",
		},
		name,
	)
}

func (w *words) margin(pos int) bool {
	at := w.start(pos)

	return at == 0 || w.text[at-1] == '\n'
}

func (w *words) blocks() []block {
	var out []block

	for pos := range w.all {
		closing := slices.Contains([]string{")", "]", "}"}, w.is(pos))
		if w.margin(pos) && !closing || len(out) == 0 {
			out = append(out, block{first: pos, last: pos + 1})
		} else {
			out[len(out)-1].last = pos + 1
		}
	}

	return out
}

// subject is the place of the name that a block declares or gives an equation for.
func (w *words) subject(one block) int {
	pos := one.first
	for pos < one.last && anttModifier(w.is(pos)) {
		pos++
	}

	if pos >= one.last || !w.isWord(pos) || w.is(pos) == kwFrom || w.is(pos) == kwMod {
		return -1
	}

	return pos
}

// typed gives the place of the colon of a declaration and the place where its body begins.
//
//nolint:gocritic,revive // nonamedreturns forbids the names they ask for
func (w *words) typed(one block, name int) (int, int) {
	colon := w.find(name+1, one.last, ":", "=", kwWhere)
	if w.is(colon) != ":" {
		return -1, colon
	}

	return colon, w.find(colon+1, one.last, "=", kwWhere)
}

func (w *words) declaration(out *File, one block, declared map[string]int) {
	if w.is(one.first) == kwFrom {
		w.imports(out, one)

		return
	}

	name := w.subject(one)
	if name < 0 {
		return
	}

	text := w.is(name)
	colon, body := w.typed(one, name)
	whole := Span{Start: w.start(one.first), End: w.stop(one.last - 1)}

	if made, seen := declared[text]; seen && colon < 0 {
		item := &out.Items[made]
		item.Whole.End = whole.End
		item.Hash = sha256.Sum256([]byte(out.Text[item.Whole.Start:item.Whole.End]))

		return
	}

	declared[text] = len(out.Items)

	out.Items = append(out.Items, Item{
		Kind:      w.anttKind(out.Path, one),
		Name:      text,
		Path:      text,
		Container: "",
		Signature: strings.TrimSpace(out.Text[whole.Start:max(w.stop(body-1), w.stop(name))]),
		Doc:       "",
		Clauses:   nil,
		Public:    w.public(one, name),
		Ghost:     true,
		Test:      false,
		At:        Span{Start: w.start(name), End: w.stop(name)},
		Body: Span{
			Start: w.start(min(body, one.last)),
			End:   max(w.start(min(body, one.last)), whole.End),
		},
		Whole: whole,
		Hash:  sha256.Sum256([]byte(out.Text[whole.Start:whole.End])),
	})
}

func (w *words) public(one block, name int) bool {
	for pos := one.first; pos < name; pos++ {
		if w.is(pos) == kwPub {
			return true
		}
	}

	return false
}

func (w *words) anttKind(path string, one block) Kind {
	lemma := func(word string) bool { return w.is(one.first) == word || w.is(one.first+1) == word }

	switch {
	case slices.ContainsFunc([]string{kwLemma, "theorem"}, lemma):
		return Lemma
	case strings.Contains("/"+strings.ReplaceAll(path, "\\", "/"), "/proofs/"):
		return Proof
	default:
		return Spec
	}
}

// imports reads "from a.b use c, d".
func (w *words) imports(out *File, one block) {
	var module []string

	pos := one.first + 1
	for ; pos < one.last && w.is(pos) != kwUse; pos++ {
		if w.isWord(pos) {
			module = append(module, w.is(pos))
		}
	}

	for pos++; pos < one.last; pos++ {
		if w.isWord(pos) {
			out.Uses = append(out.Uses, Use{
				Name: w.is(pos), Path: strings.Join(append(slices.Clip(module), w.is(pos)), "::"),
				At: Span{Start: w.start(pos), End: w.stop(pos)}, InContract: false, Vis: "",
			})
		}
	}
}

type anttReader struct {
	*facts

	declared               map[int]bool
	constructors, imported map[string]bool
}

func readAnTTFacts(out *facts) {
	read := anttWords(out.text)
	out.words = *read
	walk := &anttReader{
		facts: out, declared: map[int]bool{},
		constructors: map[string]bool{}, imported: map[string]bool{},
	}

	for index := range out.file.Items {
		walk.declared[out.file.Items[index].At.Start] = true
	}

	for _, use := range out.file.Uses {
		walk.imported[use.Name] = true
	}

	for _, one := range read.blocks() {
		walk.constructed(one)
	}

	for _, one := range read.blocks() {
		walk.block(one)
	}
}

func (r *anttReader) block(one block) {
	if r.is(one.first) == kwMod {
		return
	}

	first := one.first
	if r.is(first) == kwFrom {
		first = r.find(first, one.last, kwUse)
	}

	// What stands in front of a declared name is a modifier, never a use of a name.
	for first < one.last && anttModifier(r.is(first)) {
		first++
	}

	name, subject := r.subject(one), ""
	if name >= 0 {
		subject = r.is(name)
		r.patterns(one, name)
	}

	r.binders(one)

	for pos := first; pos < one.last; pos++ {
		r.word(pos, subject)
	}
}

func (r *anttReader) introduce(pos, until int) {
	text := r.is(pos)
	if !r.isWord(pos) || anttKeyword(text) || anttConstructor(text) {
		return
	}

	r.bind(&binding{
		name: text, steps: nil, at: Span{Start: r.start(pos), End: r.stop(pos)},
		from: r.start(pos), to: until, first: pos, last: pos, kind: Local, mode: untyped,
	})
}

// constructed notes the constructors that a data block declares.
func (r *anttReader) constructed(one block) {
	pos := one.first
	for pos < one.last && anttModifier(r.is(pos)) && r.is(pos) != kwData {
		pos++
	}

	if r.is(pos) == kwData {
		r.declares(r.find(pos, one.last, kwWhere), one.last)
	}
}

// declares notes the names in front of each colon that follows the where of a data block.
func (r *anttReader) declares(where, last int) {
	naming := false

	// A line indented further than the first constructor continues the one above it.
	for pos := where + 1; pos < last; pos++ {
		naming = naming || pos == where+1 || r.broken(pos) && r.column(pos) == r.column(where+1)

		switch {
		case r.is(pos) == ":":
			naming = false
		case naming && r.isWord(pos):
			r.constructors[r.is(pos)] = true
		default:
		}
	}
}

// broken is true where a line ends between the lexeme and the one before it.
func (w *words) broken(pos int) bool {
	return pos > 0 && strings.Contains(w.text[w.stop(pos-1):w.start(pos)], "\n")
}

// labelled is true of the label of a record's field or of a named argument.
func (w *words) labelled(pos int) bool {
	before := w.is(pos - 1)

	return w.is(pos+1) == "=" && (before == "{" || before == "⦃" || before == ";")
}

// constructs is true of a word of a pattern that names a constructor or a label.
func (r *anttReader) constructs(pos int) bool {
	text, next := r.is(pos), r.is(pos+1)
	applied := r.is(pos-1) == "(" &&
		(r.isWord(pos+1) || next == "(" || next == "{" || next == "⦃")

	return applied || r.labelled(pos) || r.constructors[text] || r.imported[text]
}

// patterns binds the words of the left side of an equation.
func (r *anttReader) patterns(one block, name int) {
	colon, body := r.typed(one, name)
	if colon >= 0 || r.is(body) != "=" {
		return
	}

	for pos := name + 1; pos < body; pos++ {
		if !r.constructs(pos) {
			r.introduce(pos, r.stop(one.last-1))
		}
	}
}

// binders binds what λ, ∀, let and (x : A) bring in.
func (r *anttReader) binders(one block) {
	for pos := one.first; pos < one.last; pos++ {
		switch r.is(pos) {
		case "λ", "∀", kwLet:
			r.abstraction(pos, one)
		case "(", "{", "⦃":
			r.group(pos, one)
		default:
		}
	}
}

// abstraction binds the names behind λ, ∀ or let.
func (r *anttReader) abstraction(pos int, one block) {
	end := r.find(pos+1, one.last, ".", "=", ":", "→")
	until := r.find(pos+1, one.last, ";")

	for bound := pos + 1; bound < end; bound++ {
		// group binds "(x : A)", whose type is no name of the lambda.
		if after := r.after(bound); after > bound+1 && r.find(bound+1, after-1, ":") < after-1 {
			bound = after - 1

			continue
		}

		r.introduce(bound, r.stop(until-1))
	}
}

// group binds the names of a bracket such as (x y : A).
func (r *anttReader) group(pos int, one block) {
	colon := pos + 1
	for r.isWord(colon) {
		colon++
	}

	implicit := r.is(pos) == "{" && (r.is(colon) == "}" || r.is(colon) == ",") &&
		r.equation(one, pos)
	if r.is(colon) != ":" && !implicit {
		return
	}

	for at := pos + 1; at < colon; at++ {
		if !implicit || !r.constructs(at) {
			r.introduce(at, r.stop(one.last-1))
		}
	}
}

// equation is true where the lexeme stands left of an equals sign on its line.
func (w *words) equation(one block, pos int) bool {
	for before := pos - 1; before >= one.first && !w.broken(before+1); before-- {
		if slices.Contains([]string{":", "=", "→", "λ", kwLet}, w.is(before)) &&
			!w.labelled(before-1) {
			return false
		}
	}

	for after := pos + 1; after < one.last && !w.broken(after); after++ {
		if w.is(after) == "=" && !w.labelled(after-1) {
			return true
		}
	}

	return false
}

func (w *words) column(pos int) int {
	at := w.start(pos)

	return at - strings.LastIndexByte(w.text[:at], '\n')
}

// joined is true when nothing stands between the two lexemes.
func (w *words) joined(one, other int) bool { return one >= 0 && w.stop(one) == w.start(other) }

func (r *anttReader) word(pos int, subject string) {
	text := r.is(pos)
	if r.nameless(pos) {
		return
	}

	one := site{
		parts: []string{text}, owner: nil, at: Span{Start: r.start(pos), End: r.stop(pos)},
		tok: pos, bind: -1, role: plain, called: false,
	}

	switch {
	case r.declared[one.at.Start]:
		one.role = declares
	case r.projected(pos):
		r.field(&one, pos, subject)
	case strings.HasPrefix(text, anttLoop) && r.is(pos+1) == "=":
		one.role, one.owner = ofFunction, []string{subject}
		one.trim(anttLoop, "")
	case strings.HasSuffix(text, anttGiven):
		one.role = ofFunction
		one.trim("", anttGiven)
	case r.labelled(pos):
	default:
		one.bind = r.local(text, one.at.Start)
	}

	r.sites = append(r.sites, one)
}

// nameless is true of a sign and of a reserved word, which names a field only behind a dot.
func (r *anttReader) nameless(pos int) bool {
	modifying := r.is(pos) == "instance" && anttModifier(r.is(pos+1))

	return !r.isWord(pos) || modifying || anttKeyword(r.is(pos)) && !r.projected(pos)
}

// projected is true of a word that hangs on a dot.
func (r *anttReader) projected(pos int) bool {
	dot := pos - 1

	return r.is(dot) == "." && r.joined(dot, pos) && r.joined(dot-1, dot)
}

// field places a word behind a dot.
func (r *anttReader) field(one *site, pos int, subject string) {
	switch {
	case r.is(pos-len(".x")) == specsModule:
		one.role = specName
	case r.is(pos) == anttNow:
		one.role = member
	default:
		one.role, one.owner = ofFunction, []string{subject}
		one.trim("", anttIterator)
	}
}

// trim leaves the part of a generated name that is a name of the source.
func (s *site) trim(prefix, suffix string) {
	name := s.parts[0]
	if rest, cut := strings.CutPrefix(name, prefix); cut && rest != "" {
		s.at.Start += len(prefix)
		name = rest
	}

	if rest, cut := strings.CutSuffix(name, suffix); cut && rest != "" {
		s.at.End -= len(suffix)
		name = rest
	}

	s.parts = []string{name}
}
