package ide

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/graph"
)

// Group says where a word that completes comes from. The lower one is offered first.
type Group uint8

const (
	FromHere Group = iota
	FromMember
	FromFile
	FromLanguage
	FromSnippet
	FromElsewhere
)

// Addition is text to add at a place, such as a use line.
type Addition struct {
	Text string
	At   int
}

// Word is one completion. It replaces the bytes from From to the cursor with Insert.
type Word struct {
	Use *Addition
	// Item is what the word names, where it names a declaration.
	Item                  *Item
	Label, Insert, Detail string
	From                  int
	Kind                  Kind
	Group                 Group
	Snippet, Keyword      bool
}

const (
	kwSpec      = "spec"
	kwTest      = "test"
	wordEnsures = "ensures"
	wordNeeds   = "requires"
	// second is the step over one lexeme.
	second    = 2
	headWords = 3
)

// reading is the lexemes of a file before an offset, without comments.
type reading struct {
	// match holds the opening place of each closing bracket.
	match map[int]int
	text  string
	all   []lexeme
	// open holds the places of the brackets that are still open, outermost first.
	open []int
}

func readUpTo(text string, offset int) *reading {
	out := &reading{text: text, all: nil, open: nil, match: map[int]int{}}
	out.all = withoutContractComments(text, slices.DeleteFunc(lex(text[:offset]),
		func(one lexeme) bool { return one.class == comment }))

	for pos := range out.all {
		switch out.is(pos) {
		case "(", "[", "{":
			out.open = append(out.open, pos)
		case ")", "]", "}":
			if last := len(out.open) - 1; last >= 0 {
				out.match[pos] = out.open[last]
				out.open = out.open[:last]
			}
		default:
		}
	}

	return out
}

// proofText follows the braces of a file to know where the proof language is written.
type proofText struct {
	text    string
	all     []lexeme
	clauses []bool
	inside  int
}

// withoutContractComments leaves out the comments of the proof language inside a clause, which
// may hold brackets that close nothing.
func withoutContractComments(text string, all []lexeme) []lexeme {
	walk := &proofText{text: text, all: all, clauses: nil, inside: 0}
	out := all[:0]
	nested := 0

	for pos := 0; pos < len(all); pos++ {
		switch {
		case walk.inside > 0 && walk.opensComment(pos):
			nested++
			pos++
		case nested > 0:
			if walk.pair(pos, "-}") {
				nested--
				pos++
			}
		case walk.inside > 0 && walk.pair(pos, "--"):
			pos = walk.lineEnd(pos)
		default:
			walk.brace(pos, out)
			out = append(out, all[pos])
		}
	}

	return out
}

func (p *proofText) pair(pos int, both string) bool {
	return pos+1 < len(p.all) && p.all[pos].end == p.all[pos+1].start &&
		p.text[p.all[pos].start:p.all[pos+1].end] == both
}

// A block comment has a space behind its opening, a negative number has none.
func (p *proofText) opensComment(pos int) bool {
	return p.pair(pos, "{-") && p.all[pos+1].end < len(p.text) &&
		strings.IndexByte(" \r\n", p.text[p.all[pos+1].end]) >= 0
}

func (p *proofText) lineEnd(pos int) int {
	for pos+1 < len(p.all) && !strings.Contains(p.text[p.all[pos].end:p.all[pos+1].start], "\n") {
		pos++
	}

	return pos
}

// brace counts the brace at pos, behind the lexemes kept so far.
func (p *proofText) brace(pos int, kept []lexeme) {
	switch p.text[p.all[pos].start:p.all[pos].end] {
	case "{":
		opens := p.inside > 0 || slices.ContainsFunc(kept[max(0, len(kept)-headWords):],
			func(one lexeme) bool {
				before := p.text[one.start:one.end]

				return before == kwGhost || slices.Contains(clauseWords(), before)
			})
		p.clauses = append(p.clauses, opens)

		if opens {
			p.inside++
		}
	case "}":
		if last := len(p.clauses) - 1; last >= 0 {
			if p.clauses[last] {
				p.inside--
			}

			p.clauses = p.clauses[:last]
		}
	default:
	}
}

func (r *reading) is(pos int) string {
	if pos < 0 || pos >= len(r.all) || r.all[pos].class == literal {
		return ""
	}

	return r.text[r.all[pos].start:r.all[pos].end]
}

func (r *reading) isWord(pos int) bool {
	return pos >= 0 && pos < len(r.all) && r.all[pos].class == word
}

func clauseWords() []string {
	return []string{
		wordNeeds, wordEnsures, "total_if", "panics_only_if", "always", "canceled", kwSpec,
	}
}

// clauseHead gives the place of the clause word whose block opens at brace.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (r *reading) clauseHead(brace int) (int, string, bool) {
	for pos := brace - 1; pos >= 0 && pos >= brace-headWords; pos-- {
		text := r.is(pos)
		if slices.Contains(clauseWords(), text) || text == kwGhost {
			return pos, text, true
		}

		if !r.isWord(pos) && text != "*" && text != ":" {
			break
		}
	}

	return 0, "", false
}

// header gives the place of the fn whose signature or contract the place end stands behind.
func (r *reading) header(end int) (int, bool) {
	for pos := end - 1; pos >= 0; pos-- {
		switch r.is(pos) {
		case "fn":
			return pos, true
		case ")", "]":
			if open, ok := r.match[pos]; ok {
				pos = open
			}
		case "}":
			open, ok := r.match[pos]
			if !ok {
				return 0, false
			}

			head, _, clause := r.clauseHead(open)
			if !clause {
				return 0, false
			}

			pos = head
		case "{", ";", "(", "[":
			return 0, false
		default:
		}
	}

	return 0, false
}

type param struct {
	name, kind string
}

// params reads the parameters of the fn at pos.
func (r *reading) params(pos int) []param {
	open := pos + 1
	for open < len(r.all) && r.is(open) != "(" {
		open++
	}

	var out []param

	depth, angles := 0, 0

	for spot := open; spot < len(r.all); spot++ {
		depth += bracketStep(r.is(spot), "([{", ")]}")
		angles += bracketStep(r.is(spot), "<", ">")

		if depth == 0 {
			break
		}

		if depth == 1 && angles == 0 {
			if found, ok := r.paramAt(spot); ok {
				out = append(out, found)
			}
		}
	}

	return out
}

// step is how a bracket changes the depth.
func bracketStep(text, opening, closing string) int {
	switch {
	case len(text) != 1:
		return 0
	case strings.Contains(opening, text):
		return 1
	case strings.Contains(closing, text):
		return -1
	default:
		return 0
	}
}

func (r *reading) paramAt(pos int) (param, bool) {
	switch {
	case r.is(pos) == kwSelf:
		return param{name: kwSelf, kind: r.mutability(pos - 1)}, true
	case r.is(pos) == ":" && r.isWord(pos-1) && r.is(pos-1) != kwSelf:
		return param{name: r.is(pos - 1), kind: r.mutability(pos + 1)}, true
	default:
		return param{name: "", kind: ""}, false
	}
}

// mutability is "mut" for &mut, "ref" for & and nothing for a value.
func (r *reading) mutability(pos int) string {
	// Behind a lifetime, or before self.
	for _, spot := range []int{pos, pos + 1, pos - 1} {
		if r.is(spot) == kwMut && (r.is(spot-1) == "&" || r.is(spot-second) == "&") {
			return kwMut
		}
	}

	if r.is(pos) == "&" || r.is(pos) == kwSelf && r.is(pos-1) == "&" {
		return kwRef
	}

	return ""
}

// locals are the names that let and for bind between the brace of a body and the cursor.
func (r *reading) locals(from int) []string {
	var out []string

	for pos := from; pos < len(r.all); pos++ {
		switch r.is(pos) {
		case "let":
			out = append(out, r.bound(pos, "=")...)
		case kwFor:
			out = append(out, r.bound(pos, "in")...)
		default:
		}
	}

	return out
}

// bound are the names in the pattern behind pos, which ends at stop.
func (r *reading) bound(pos int, stop string) []string {
	var out []string

	for spot := pos + 1; spot < len(r.all); spot++ {
		text := r.is(spot)
		if slices.Contains([]string{stop, ";", ":", "{"}, text) {
			break
		}

		first, _ := utf8.DecodeRuneInString(text)
		if r.isWord(spot) && !keyword(text) && unicode.IsLower(first) &&
			r.is(spot+1) != "::" && r.is(spot+1) != "(" {
			out = append(out, text)
		}
	}

	return out
}

// place is where the cursor stands.
type cursor struct {
	*reading

	clause     string
	params     []param
	locals     []string
	inAttr     bool
	derive     bool
	header     bool
	body       bool
	structBody bool
	use        bool
}

func placeOf(text string, offset int) *cursor {
	out := &cursor{
		reading: readUpTo(text, offset), clause: "", params: nil, locals: nil, inAttr: false,
		derive: false, header: false, body: false, structBody: false, use: false,
	}

	for _, open := range out.open {
		switch out.is(open) {
		case "[":
			out.attribute(open)
		case "{":
			out.enter(open)
		default:
		}
	}

	if fn, ok := out.reading.header(len(out.all)); ok && !out.body {
		out.header = out.clause == ""
		out.params = out.reading.params(fn)
	}

	out.use = out.inUse()

	return out
}

func (p *cursor) attribute(open int) {
	if p.is(open-1) == "#" || p.is(open-1) == "!" && p.is(open-second) == "#" {
		p.inAttr = true
		p.derive = p.is(open+1) == "derive" && p.is(open+second) == "("
	}
}

func (p *cursor) inUse() bool {
	for pos := range slices.Backward(p.all) {
		switch p.is(pos) {
		case ";", "}":
			return false
		case kwUse:
			return true
		default:
		}
	}

	return false
}

// grouped says that the cursor stands between the braces of a use line.
func (p *cursor) grouped() bool {
	last := len(p.open) - 1

	return last >= 0 && p.is(p.open[last]) == "{" && p.is(p.open[last]-1) == "::"
}

// enter notes what the block that opens at brace is.
func (p *cursor) enter(brace int) {
	if head, kind, ok := p.clauseHead(brace); ok {
		p.clause = kind

		if fn, ok := p.reading.header(head); ok {
			p.params = p.reading.params(fn)
		}

		return
	}

	if fn, ok := p.reading.header(brace); ok {
		p.body = true
		p.params = p.reading.params(fn)
		p.locals = p.reading.locals(brace)

		return
	}

	for pos := brace - 1; pos >= 0; pos-- {
		switch p.is(pos) {
		case kwStruct:
			p.structBody = true

			return
		case "{", "}", ";", "fn", kwImpl, kwTrait, kwMod, kwEnum:
			return
		default:
		}
	}
}

// Quiet says that the offset is inside a comment or a text, where nothing is completed.
func Quiet(lang Lang, text string, offset int) bool {
	if lang == AnTT {
		line := text[strings.LastIndexByte(text[:offset], '\n')+1 : offset]

		return strings.Contains(line, "--") || strings.Count(line, `"`)%2 == 1
	}

	all := lex(text[:offset])
	if len(all) == 0 {
		return false
	}

	// Only the last lexeme before the cursor can still hold it.
	one := all[len(all)-1]
	last := text[one.start:offset]

	switch {
	case one.class == comment:
		return one.open || one.end == offset && strings.HasPrefix(last, "//")
	case one.class == literal && one.open:
		return strings.ContainsAny(last, `"'`)
	default:
		return false
	}
}

var symbolHead = regexp.MustCompile(`\\[^\s\\]*$`)

// Complete is what may stand at the offset, best first.
func (s *Snapshot) Complete(file *File, offset int) []Word {
	if offset < 0 || offset > len(file.Text) || Quiet(file.Lang, file.Text, offset) {
		return nil
	}

	before := file.Text[:offset]
	line := before[strings.LastIndexByte(before, '\n')+1:]

	if typed := symbolHead.FindString(line); typed != "" {
		return symbolWords(typed, offset-len(typed))
	}

	from := wordStart(before)
	found := &completion{snapshot: s, file: file, out: nil, seen: map[string]bool{}}

	if file.Lang == AnTT {
		// A lone word reads as a declaration, so the one being typed is not offered to itself.
		for index := range file.Items {
			if at := file.Items[index].At; at.Start == from && at.End == offset {
				found.seen[file.Items[index].Name] = true
			}
		}

		found.names()
		found.snippets(anttSnippets(levelBinder(file.Text)))
	} else {
		found.rattle(placeOf(file.Text, from), before[:from])
	}

	return ranked(found.out, before[from:], from)
}

// wordStart is where the word that ends the text begins.
func wordStart(text string) int {
	from := len(text)
	for from > 0 {
		char, size := utf8.DecodeLastRuneInString(text[:from])
		if char != '_' && !unicode.IsLetter(char) && !unicode.IsDigit(char) {
			break
		}

		from -= size
	}

	return from
}

func symbolWords(typed string, from int) []Word {
	var out []Word

	for _, one := range ProofSymbols() {
		if strings.HasPrefix(one.Input, typed) {
			out = append(out, Word{
				Use:     nil,
				Item:    nil,
				Label:   one.Input + " " + one.Text,
				Insert:  one.Text,
				Detail:  one.Name,
				From:    from,
				Kind:    Const,
				Group:   FromHere,
				Snippet: false,
				Keyword: false,
			})
		}
	}

	// The one whose whole name is typed comes first.
	slices.SortStableFunc(out, func(one, other Word) int {
		return len(one.Label) - len(one.Insert) - (len(other.Label) - len(other.Insert))
	})

	return out
}

// ranked keeps the words that hold the typed letters in order, those that begin with them first.
func ranked(all []Word, typed string, from int) []Word {
	typed = strings.ToLower(typed)

	all = slices.DeleteFunc(all, func(one Word) bool {
		rest := typed
		for _, char := range strings.ToLower(one.Label) {
			if first, size := utf8.DecodeRuneInString(rest); size > 0 && first == char {
				rest = rest[size:]
			}
		}

		return rest != ""
	})

	later := func(one *Word) int {
		if strings.HasPrefix(strings.ToLower(one.Label), typed) {
			return 0
		}

		return 1
	}

	slices.SortStableFunc(all, func(one, other Word) int {
		if diff := later(&one) - later(&other); diff != 0 {
			return diff
		}

		return int(one.Group) - int(other.Group)
	})

	for index := range all {
		all[index].From = from
	}

	return all
}

type completion struct {
	snapshot *Snapshot
	file     *File
	seen     map[string]bool
	out      []Word
}

func (w *completion) add(label string, kind Kind, group Group, detail string) *Word {
	if w.seen[label] || label == "" {
		return nil
	}

	w.seen[label] = true
	w.out = append(w.out, Word{
		Use: nil, Item: nil, Label: label, Insert: label, Detail: detail, From: 0, Kind: kind,
		Group: group, Snippet: false, Keyword: false,
	})

	return &w.out[len(w.out)-1]
}

func (w *completion) keywords(all string) {
	for one := range strings.FieldsSeq(all) {
		if made := w.add(one, Local, FromLanguage, ""); made != nil {
			made.Keyword = true
		}
	}
}

func (w *completion) declared(file string, item *Item, group Group) {
	detail := uncommentedIn(file, item.Signature)
	if made := w.add(item.Name, item.Kind, group, detail); made != nil {
		made.Item = item
	}
}

func (w *completion) targets(all []Target, group Group) {
	for index := range all {
		item := &all[index].Item
		w.declared(all[index].File, item, group)
	}
}

func (w *completion) rattle(here *cursor, before string) {
	trimmed := strings.TrimRight(before, " \t\r\n")

	switch {
	case here.inAttr && here.derive:
		w.derives()
	case here.inAttr:
		w.attributes()
	case strings.HasSuffix(trimmed, "::"), here.use && here.grouped():
		w.path(here)
	case strings.HasSuffix(before, ".") && !strings.HasSuffix(before, ".."):
		w.dot(here, len(before))
	case here.use:
		w.roots()
	default:
		w.plain(here)
	}
}

// plain completes a name that no path and no receiver leads to.
func (w *completion) plain(here *cursor) {
	switch {
	case here.clause != "":
		w.contract(here)
	case here.header:
		w.keywords(strings.Join(clauseWords(), " ") + " where")
		w.snippets(clauseSnippets())
	case here.body:
		w.body(here)
	case here.structBody:
		w.keywords("pub ghost")
		w.names()
		w.snippets(structSnippets())
	default:
		w.keywords("pub fn struct enum impl trait use mod const static type unsafe ghost extern")
		w.snippets(itemSnippets())
		w.names()
	}
}

func (w *completion) derives() {
	all := "Clone Copy Debug Default Drop Eq Hash PartialEq PartialOrd Ord"
	for one := range strings.FieldsSeq(all) {
		w.add(one, Trait, FromLanguage, "derive")
	}
}

func (w *completion) attributes() {
	for _, one := range [][second]string{
		{"total", "never panics and always returns"},
		{"never_panics", "never panics"},
		{"unconfined", ""},
		{kwTest, "a test"},
		{"derive", "derive($1)"},
		{"cfg", "cfg($1)"},
		{"targets", "targets(\"$1\")"},
		{"dialect", "dialect($1)"},
		{"inline", ""},
		{"allow", "allow($1)"},
		{"must_use", ""},
	} {
		made := w.add(one[0], Macro, FromLanguage, one[1])
		if made != nil && strings.Contains(one[1], "$1") {
			made.Insert, made.Detail, made.Snippet = one[1], "", true
		}
	}
}

func (w *completion) contract(here *cursor) {
	if strings.HasPrefix(here.clause, wordEnsures) {
		w.add("result", Local, FromHere, "what the function returns")
	}

	for _, one := range here.params {
		w.add(one.name, Param, FromHere, "")
	}

	w.add("specs", Module, FromFile, "the words of specs/")
	w.names()
}

func (w *completion) body(here *cursor) {
	for _, one := range slices.Backward(here.locals) {
		w.add(one, Local, FromHere, "")
	}

	for _, one := range here.params {
		w.add(one.name, Param, FromHere, "")
	}

	w.keywords("let mut if else match while for in loop return break continue true false " +
		"unsafe ghost self Self crate super move as")
	w.snippets(bodySnippets())
	w.names()
}

// names adds what a plain name can mean: the file's own, then what a use line would bring.
func (w *completion) names() {
	w.targets(w.snapshot.Visible(w.file.Path, 0), FromFile)
	w.imports()
}

func (w *completion) dot(here *cursor, end int) {
	if here.clause != "" && len(here.all) >= second {
		receiver := here.is(len(here.all) - second)
		if receiver == "specs" {
			w.specs()

			return
		}

		w.states(here.params, receiver)
	}

	w.targets(w.snapshot.Members(w.file.Path, end), FromMember)
}

// states are the words for the value of a parameter before and after the call.
func (w *completion) states(params []param, receiver string) {
	for _, one := range params {
		switch {
		case one.name != receiver:
		case one.kind == kwMut:
			w.add("old", Field, FromHere, "before the call")
			w.add("new", Field, FromHere, "after the call")
		case one.kind == kwRef:
			w.add("now", Field, FromHere, "the value behind the reference")
		default:
		}
	}
}

var specDecl = regexp.MustCompile(`(?m)^(?:pub\s+|abbrev\s+)*([\pL_][^\s:(){}\[\]]*)\s*:`)

// specs are the names that the project's specs/ folder declares.
func (w *completion) specs() {
	for _, name := range w.snapshot.paths() {
		one := w.snapshot.files[name]
		if one.pkg != "" || !strings.HasSuffix(name, ".antt") ||
			!strings.Contains(filepath.ToSlash(name), "/specs/") {
			continue
		}

		for _, found := range specDecl.FindAllStringSubmatch(one.text, -1) {
			w.add(found[1], Spec, FromMember, "in "+filepath.Base(name))
		}
	}
}

// roots are the names that a use line can begin with.
func (w *completion) roots() {
	w.add(kwCrate, Module, FromFile, "this crate")

	for _, one := range w.locked() {
		w.add(one.module, Module, FromFile, one.full)
	}

	w.targets(w.snapshot.Visible(w.file.Path, 0), FromElsewhere)
}

// path completes what follows "::".
func (w *completion) path(here *cursor) {
	var parts []string

	pos := len(here.all) - 1
	// Inside a group, the path stands before the brace.
	for pos >= 0 && here.is(pos) != "::" {
		pos--
	}

	for ; pos > 0 && here.is(pos) == "::" && here.isWord(pos-1); pos -= second {
		parts = append([]string{here.is(pos - 1)}, parts...)
	}

	if len(parts) == 0 {
		return
	}

	w.below(parts)
	w.targets(w.snapshot.Members(w.file.Path, here.all[len(here.all)-1].end), FromMember)
}

// below adds the items that stand in the crate, module or type that the path names.
func (w *completion) below(parts []string) {
	snap := w.snapshot
	snap.index()

	from := snap.files[key(w.file.Path)]
	if from == nil {
		return
	}

	target := w.rootAt(from, parts[0])
	if target.rooted {
		parts = parts[1:]
	}

	target.from, target.parts = from.pkg, parts

	for _, name := range snap.paths() {
		one := snap.files[name]
		items := one.parsed().Items

		for index := range items {
			if item := &items[index]; target.holds(one, item) {
				w.declared(name, item, FromMember)
			}
		}
	}

	if target.rooted {
		w.modules(target.pkg, join(target.module, strings.Join(parts, "::")))
	}
}

// pathAt is what a path names: the package and module it starts in, and what follows.
type pathAt struct {
	from, pkg, module string
	parts             []string
	// rooted is a path that starts in a crate.
	rooted bool
}

// rootAt says where a path that starts with first begins, and whether it starts in a crate.
func (w *completion) rootAt(from *source, first string) pathAt {
	out := pathAt{from: from.pkg, pkg: from.pkg, module: "", parts: nil, rooted: true}

	if module, ok := rootOf(first, from.module); ok {
		out.module = module

		return out
	}

	if pkg := w.snapshot.names[first]; pkg != "" {
		out.pkg = pkg

		return out
	}

	for _, one := range w.locked() {
		if one.module == first {
			out.pkg = one.full

			return out
		}
	}

	out.rooted = false

	return out
}

func (p *pathAt) holds(one *source, item *Item) bool {
	if item.Kind == Impl || one.pkg != p.from && !item.Public {
		return false
	}

	if p.rooted || len(p.parts) > 1 {
		path := join(p.module, strings.Join(p.parts, "::"))

		return one.pkg == p.pkg && below(join(one.module, item.Path), path)
	}

	return len(p.parts) == 1 && p.direct(one, item)
}

// direct says whether the item stands right below a name of one part.
func (p *pathAt) direct(one *source, item *Item) bool {
	return item.Container == p.parts[0] || one.module == p.parts[0] && item.Container == ""
}

// below says whether full is a name right below the path.
func below(full, path string) bool {
	if path != "" {
		rest, ok := strings.CutPrefix(full, path+"::")

		return ok && !strings.Contains(rest, "::")
	}

	return !strings.Contains(full, "::")
}

// modules adds the files that are modules right below the path.
func (w *completion) modules(pkg, path string) {
	for _, name := range w.snapshot.paths() {
		one := w.snapshot.files[name]
		if one.pkg == pkg && one.module != "" && below(one.module, path) {
			w.add(one.module[strings.LastIndex(one.module, ":")+1:], Module, FromMember, "")
		}
	}
}

type lockedModule struct{ full, module string }

// locked is each locked package with the name that its code is imported by, which is the name
// of its rattle_library. A package without one is left out.
func (w *completion) locked() []lockedModule {
	snap := w.snapshot

	var out []lockedModule

	seen := map[string]bool{}

	for _, name := range snap.paths() {
		one := snap.files[name]
		if one.pkg == "" || seen[one.pkg] {
			continue
		}

		seen[one.pkg] = true

		root, _, cut := strings.Cut(name, string(os.PathSeparator)+".rtly"+string(os.PathSeparator))
		if !cut {
			continue
		}

		if crate := declaredCrate(graph.Folder(root, one.pkg, one.version)); crate != "" {
			out = append(out, lockedModule{full: one.pkg, module: crate})
		}
	}

	return out
}

//nolint:gochecknoglobals // a locked version never changes, so its crate is read once
var crates sync.Map

func declaredCrate(folder string) string {
	if known, ok := crates.Load(folder); ok {
		if crate, isText := known.(string); isText {
			return crate
		}
	}

	names, err := claims.Declared(folder)
	if err != nil || len(names) == 0 || names[0] == "" {
		return ""
	}

	crates.Store(folder, names[0])

	return names[0]
}

// imports adds the public items of other modules and locked packages, each with its use line.
func (w *completion) imports() {
	snap := w.snapshot
	from := snap.files[key(w.file.Path)]

	if from == nil || w.file.Lang != Rattle {
		return
	}

	roots := map[string]string{"": kwCrate}
	for _, one := range w.locked() {
		roots[one.full] = one.module
	}

	var spot *Addition

	for _, name := range snap.paths() {
		one := snap.files[name]
		if root, known := roots[one.pkg]; known && elsewhere(one, from) {
			spot = w.offerAll(one, root, spot)
		}
	}
}

// elsewhere says whether a file holds another module than the one typed in.
func elsewhere(one, from *source) bool {
	return one != from && one.parsed().Lang == Rattle &&
		(one.pkg != from.pkg || one.module != from.module)
}

func (w *completion) offerAll(one *source, root string, spot *Addition) *Addition {
	items := one.parsed().Items
	for index := range items {
		if item := &items[index]; importable(item) {
			spot = w.offer(item, join(root, join(one.module, item.Name)), spot)
		}
	}

	return spot
}

func importable(item *Item) bool {
	top := item.Container == "" || item.Kind == Module

	return item.Public && !item.Test && top && item.Kind != Impl && item.Path == item.Name
}

// offer adds an item of another module, with the use line that brings it where it is missing.
func (w *completion) offer(item *Item, path string, spot *Addition) *Addition {
	state := w.used(item.Name, path)
	if state == useTaken {
		return spot
	}

	made := w.add(item.Name, item.Kind, FromElsewhere, "use "+path)
	if made == nil {
		return spot
	}

	made.Item = item

	if state == useThere {
		return spot
	}

	if spot == nil {
		at, lead := useSpot(w.file)
		spot = &Addition{At: at, Text: lead}
	}

	made.Use = &Addition{At: spot.At, Text: spot.Text + "use " + path + ";\n"}

	return spot
}

type useState uint8

const (
	useMissing useState = iota
	useThere
	// useTaken: the name stands for something else here.
	useTaken
)

// used says whether a use line already brings the path, or the name is taken by another one.
func (w *completion) used(name, path string) useState {
	parent, _, _ := strings.CutLast(path, "::")

	for _, use := range w.file.Uses {
		switch {
		case use.InContract:
		case use.Path == path && use.Name == name, use.Path == parent+"::*":
			return useThere
		case use.Name == name:
			return useTaken
		default:
		}
	}

	return useMissing
}

// useSpot is where a new use line goes: after the last one, else behind the head of the file.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func useSpot(file *File) (int, string) {
	last := lastUse(file.Text)
	if last < 0 {
		return headEnd(file.Text), ""
	}

	if end := strings.IndexByte(file.Text[last:], '\n'); end >= 0 {
		return last + end + 1, ""
	}

	return len(file.Text), "\n"
}

// lastUse is where the last use line outside any block ends, or -1.
func lastUse(text string) int {
	all := lex(text)
	spell := func(pos int) string { return text[all[pos].start:all[pos].end] }
	last, depth := -1, 0

	for pos := 0; pos < len(all); pos++ {
		depth += bracketStep(spell(pos), "{", "}")

		if spell(pos) != kwUse || depth != 0 {
			continue
		}

		for pos < len(all)-1 && spell(pos) != ";" {
			pos++
		}

		last = all[pos].end
	}

	return last
}

// headEnd is behind the comments and inner attributes that open a file.
func headEnd(text string) int {
	all := lex(text)
	spell := func(pos int) string {
		if pos >= len(all) {
			return ""
		}

		return text[all[pos].start:all[pos].end]
	}
	done := 0

	for pos := 0; pos < len(all); pos++ {
		switch {
		case all[pos].class == comment && !outerDoc(spell(pos)):
		case spell(pos) == "#" && spell(pos+1) == "!":
			pos = closing(pos, spell, len(all))
		default:
			start := strings.LastIndexByte(text[:all[pos].start], '\n') + 1

			return max(start, done)
		}

		done = all[pos].end
	}

	return len(text)
}

// closing is the bracket that closes the attribute which opens at pos.
func closing(pos int, spell func(int) string, count int) int {
	for depth := 0; pos < count-1; pos++ {
		depth += bracketStep(spell(pos), "[", "]")
		if spell(pos) == "]" && depth == 0 {
			break
		}
	}

	return pos
}

func outerDoc(comment string) bool {
	return strings.HasPrefix(comment, "///") && !strings.HasPrefix(comment, "////") ||
		strings.HasPrefix(comment, "/**") && len(comment) > len("/**/")
}

type snippet struct{ label, detail, body string }

func (w *completion) snippets(all []snippet) {
	for _, one := range all {
		if made := w.add(one.label, Macro, FromSnippet, one.detail); made != nil {
			made.Insert, made.Snippet = one.body, true
		}
	}
}

func clauseSnippets() []snippet {
	return []snippet{
		{"requires {}", "what a caller must show", "requires { ${1:⊤} }$0"},
		{"ensures {}", "what the function promises", "ensures ${1:name} { ${2:result ≡ $3} }$0"},
		{"total_if {}", "when it returns", "total_if { ${1:⊤} }$0"},
		{"panics_only_if {}", "when it may panic", "panics_only_if { ${1:⊤} }$0"},
	}
}

func itemSnippets() []snippet {
	return []snippet{
		{
			"fn with contract", "a total function with requires and ensures",
			"#[total]\nfn ${1:name}(${2}) -> ${3:u32}\n    requires { ${4:⊤} }\n" +
				"    ensures { ${5:result ≡ $6} }\n{\n    $0\n}",
		},
		{"#[total]", "never panics and always returns", "#[total]\n$0"},
		{kwTest, "a test function", "#[test]\nfn ${1:name}() {\n    $0\n}"},
		{
			"impl Model", "how contracts see a type",
			"impl Model for ${1:Name} {\n    ghost Value = { ${2:ℕ} };\n" +
				"    ghost ${1:Name} = { λ ${3:field}. ${4:field} };\n}",
		},
		{
			"ghost use",
			"a name for the contracts only",
			"ghost { from ${1:native.List} use ${2} };$0",
		},
	}
}

func structSnippets() []snippet {
	return []snippet{
		{"ghost invariant", "a rule every value keeps", "ghost ${1:name}: { ${2:⊤} },$0"},
	}
}

func bodySnippets() []snippet {
	return []snippet{
		{"while loop", "a loop", "while ${1:i < n} {\n    $0\n}"},
		{"for loop", "a loop over items", "for &${1:x} in ${2:items} {\n    $0\n}"},
		{"match arms", "a match", "match ${1:value} {\n    ${2:pattern} => $0,\n}"},
	}
}

func anttSnippets(binder string) []snippet {
	return []snippet{
		{
			"loop invariants", "the invariants of a function's loops",
			"abbrev pub ${1:function} " + binder + ": ${1:function}-given {" + level + ", _}\n" +
				"${1:function} = record {\n  loop-${2:x} = λ now. ${3:⊥ → ⊥};$0\n}",
		},
		{"loop invariant", "one loop's invariant", "loop-${1:x} = λ now. ${2:⊥ → ⊥};$0"},
		{
			kwLemma, "a fact proved once",
			"pub ${1:name} : (${2:x} : ${3:ℕ}) → ${4} ≡ ${5}\n${1:name} ${2:x} = ${0:grind}",
		},
		{
			"proof by cases", "a lemma over a list",
			"pub ${1:name} : (xs : List ${2:ℕ}) → ${3} ≡ ${4}\n${1:name} [] = grind\n" +
				"${1:name} (x ∷ rest) = grind (${1:name} rest)$0",
		},
		{
			kwRuleset,
			"facts for the default tactic",
			"pub ruleset default_tactic = (auto, ${1:lemma})$0",
		},
		{
			"spec", "a word for the contracts",
			"abbrev pub ${1:name} : List ℕ → ${2:ℕ}\n${1:name} [] = ${3:0}\n" +
				"${1:name} (x ∷ rest) = $0",
		},
	}
}

// Argument is a call whose arguments are being written.
type Argument struct {
	// Found is what may be called.
	Found []Target
	// Index is which argument is being written.
	Index int
	// Member is a call with a dot, whose self is not written.
	Member bool
}

// ArgumentAt is the call that the offset stands in.
func (s *Snapshot) ArgumentAt(file *File, offset int) Argument {
	here := readUpTo(file.Text, offset)

	for _, open := range slices.Backward(here.open) {
		if here.is(open) == "{" {
			break
		}

		name := here.callee(open)
		if here.is(open) == "(" && name >= 0 {
			return Argument{
				Found: s.called(file, here, name), Index: here.commas(open),
				Member: here.is(name-1) == ".",
			}
		}
	}

	return Argument{Found: nil, Index: 0, Member: false}
}

// callee is the place of the name that the bracket at open calls, or -1.
func (r *reading) callee(open int) int {
	pos := open - 1

	if r.is(pos) == ">" {
		// Type arguments stand behind a "::".
		pos = r.angle(pos)
		if r.is(pos-1) != "::" {
			return -1
		}

		pos -= second
	}

	if !r.isWord(pos) || keyword(r.is(pos)) || r.is(pos-1) == "fn" {
		return -1
	}

	return pos
}

// angle is the place of the angle bracket that the one at pos closes.
func (r *reading) angle(pos int) int {
	for depth := 0; pos >= 0; pos-- {
		depth += bracketStep(r.is(pos), ">", "<")

		if depth == 0 {
			break
		}
	}

	return pos
}

func (r *reading) commas(open int) int {
	count, depth := 0, 0

	for pos := open + 1; pos < len(r.all); pos++ {
		switch r.is(pos) {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case ",":
			if depth == 0 {
				count++
			}
		default:
		}
	}

	return count
}

func (s *Snapshot) called(file *File, here *reading, name int) []Target {
	functions := func(all []Target) []Target {
		return slices.DeleteFunc(slices.Clone(all), func(one Target) bool {
			return one.Item.Kind != Func
		})
	}

	if found := functions(s.At(file.Path, here.all[name].start)); len(found) > 0 {
		return found
	}

	// A method, or a name that no use line leads to: every function of that name.
	all := slices.DeleteFunc(functions(s.Symbols(here.is(name), 0)), func(one Target) bool {
		return one.Item.Name != here.is(name) || here.is(name-1) == "." && one.Item.Container == ""
	})

	if here.is(name-1) == "::" && here.isWord(name-second) {
		same := slices.DeleteFunc(slices.Clone(all), func(one Target) bool {
			return one.Item.Container != here.is(name-second)
		})
		if len(same) > 0 {
			return same
		}
	}

	return all
}

// Indentation is the indentation that the line starting at start should have. ok is false where
// the reader cannot tell.
func Indentation(text string, start int, unit string) (string, bool) {
	here := readUpTo(text, start)
	rest, _, _ := strings.Cut(text[start:], "\n")
	rest = strings.TrimSpace(rest)

	if len(here.all) > 0 && here.all[len(here.all)-1].open {
		return "", false
	}

	closes := rest != "" && strings.IndexByte(")]}", rest[0]) >= 0
	if fn, ok := here.header(len(here.all)); ok && !closes {
		if strings.HasPrefix(rest, "{") {
			return here.indentOf(fn), true
		}

		return here.indentOf(fn) + unit, true
	}

	return here.blockIndentation(closes, unit)
}

// blockIndentation is the indentation that the innermost open bracket gives.
func (r *reading) blockIndentation(closes bool, unit string) (string, bool) {
	last := r.is(len(r.all) - 1)
	if len(r.open) == 0 {
		return "", closes || last == ";" || last == "}"
	}

	open := r.open[len(r.open)-1]

	switch {
	case closes:
		return r.indentOf(open), true
	case slices.Contains([]string{"{", "(", "[", ";", "}", ","}, last):
		return r.indentOf(open) + unit, true
	default:
		return "", false
	}
}

// indentOf is the indentation of the line that the lexeme at pos stands on.
func (r *reading) indentOf(pos int) string {
	line := r.text[strings.LastIndexByte(r.text[:r.all[pos].start], '\n')+1:]

	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}

// Unclosed gives the indentation of the brace that ends the line before start, when the file has
// more braces that open than close and nothing that belongs inside follows.
func Unclosed(text string, start int) (string, bool) {
	here := readUpTo(text, start)
	if len(here.all) == 0 || here.is(len(here.all)-1) != "{" {
		return "", false
	}

	indent := here.indentOf(len(here.all) - 1)

	current, after, more := strings.Cut(text[start:], "\n")
	if !more || strings.TrimSpace(current) != "" {
		return "", false
	}

	next := strings.TrimLeft(after, "\r\n")
	code := strings.TrimLeft(next, " \t")

	if code != "" && len(next)-len(code) > len(indent) || braces(text) <= 0 {
		return "", false
	}

	return indent, true
}

// braces is how many more braces open than close.
func braces(text string) int {
	count := 0

	for _, one := range lex(text) {
		if one.class == sign {
			count += bracketStep(text[one.start:one.end], "{", "}")
		}
	}

	return count
}

// Slip is a mistake of writing that needs no compiler to see.
type Slip struct {
	Message string
	At      Span
}

const maxSlips = 20

// Slips are the slips of a Rattle file. Where the reader is not sure, there is none.
func (f *File) Slips() []Slip {
	if f.Lang != Rattle {
		return nil
	}

	here := readUpTo(f.Text, len(f.Text))
	out := slices.Concat(here.openEnds(), here.unpaired(), here.clauseSlips())

	slices.SortStableFunc(out, func(one, other Slip) int { return one.At.Start - other.At.Start })

	return out[:min(len(out), maxSlips)]
}

func (r *reading) slip(pos int, message string) Slip {
	return Slip{Message: message, At: Span{Start: r.all[pos].start, End: r.all[pos].end}}
}

// openEnds finds the texts and comments without an end.
func (r *reading) openEnds() []Slip {
	var out []Slip

	for _, one := range lex(r.text) {
		if !one.open {
			continue
		}

		what := "text"
		if one.class == comment {
			what = "comment"
		}

		out = append(out, Slip{
			Message: "this " + what + " is never closed",
			At:      Span{Start: one.start, End: min(one.start+second, len(r.text))},
		})
	}

	return out
}

// unpaired finds the brackets without their other half.
func (r *reading) unpaired() []Slip {
	var (
		out  []Slip
		open []int
	)

	pairs := map[string]string{")": "(", "]": "[", "}": "{"}

	for pos := range r.all {
		switch text := r.is(pos); text {
		case "(", "[", "{":
			open = append(open, pos)
		case ")", "]", "}":
			same := len(open) - 1
			for same >= 0 && r.is(open[same]) != pairs[text] {
				same--
			}

			if same < 0 {
				out = append(out, r.slip(pos, "nothing opens this "+text))

				continue
			}

			out = append(out, r.neverClosed(open[same+1:])...)
			open = open[:same]
		default:
		}
	}

	return append(out, r.neverClosed(open)...)
}

func (r *reading) neverClosed(all []int) []Slip {
	out := make([]Slip, 0, len(all))
	for _, pos := range all {
		out = append(out, r.slip(pos, "this "+r.is(pos)+" is never closed"))
	}

	return out
}

// clauseSlips finds a misspelt clause word and a clause that stands behind or inside a body.
func (r *reading) clauseSlips() []Slip {
	var out []Slip

	closing := make(map[int]int, len(r.match))
	for end, open := range r.match {
		closing[open] = end
	}

	for pos := range r.all {
		if r.is(pos) != "{" {
			continue
		}

		if meant, ok := r.misspelt(pos, closing); ok {
			out = append(out, meant)

			continue
		}

		if fn, ok := r.header(pos); ok && r.body(fn) == pos {
			// The first thing in a body, and the first thing behind it.
			for _, spot := range []int{pos + 1, closing[pos] + 1} {
				if spot > 1 && r.clause(spot) {
					out = append(out, r.slip(spot, r.is(spot)+
						" goes between the signature and the body"))
				}
			}
		}
	}

	return out
}

// body is the place of the brace that opens the body of the fn at pos, or -1.
func (r *reading) body(fn int) int {
	depth := 0

	for pos := fn + 1; pos < len(r.all); pos++ {
		text := r.is(pos)
		if depth == 0 && text == ";" {
			break
		}

		if depth == 0 && text == "{" {
			if _, _, clause := r.clauseHead(pos); !clause {
				return pos
			}
		}

		depth += bracketStep(text, "([{", ")]}")
	}

	return -1
}

// clause says whether a requires or ensures block begins at pos.
func (r *reading) clause(pos int) bool {
	switch r.is(pos) {
	case wordNeeds:
		return r.is(pos+1) == "{"
	case wordEnsures:
		return r.is(pos+1) == "{" || r.isWord(pos+1) && r.is(pos+second) == "{"
	default:
		return false
	}
}

// misspelt is a word one letter away from a clause word, whose block is followed by more.
func (r *reading) misspelt(brace int, closing map[int]int) (Slip, bool) {
	name := brace - 1
	before := r.is(name - 1)
	end, closed := closing[brace]

	if !closed || !r.isWord(name-1) && !slices.Contains([]string{")", "}", ">"}, before) ||
		r.is(end+1) != "{" && !r.clause(end+1) {
		return Slip{Message: "", At: Span{Start: 0, End: 0}}, false
	}

	for _, spot := range []int{name, name - 1} {
		if slip, ok := r.meant(spot); ok {
			return slip, true
		}
	}

	return Slip{Message: "", At: Span{Start: 0, End: 0}}, false
}

// meant is the slip of a word in a header that was meant to be a clause word.
func (r *reading) meant(spot int) (Slip, bool) {
	none := Slip{Message: "", At: Span{Start: 0, End: 0}}
	text := r.is(spot)

	if !r.isWord(spot) || slices.Contains(clauseWords(), text) || keyword(text) {
		return none, false
	}

	if _, ok := r.header(spot); !ok {
		return none, false
	}

	for _, word := range []string{wordNeeds, wordEnsures} {
		if oneAway(text, word) {
			return r.slip(spot, "unknown clause "+text+", did you mean "+word+"?"), true
		}
	}

	return none, false
}

// oneAway says whether one letter added, left out, changed or swapped turns one word into the other.
func oneAway(one, other string) bool {
	parts := middles(one, other)
	left, right := parts[0], parts[1]
	swapped := len(left) == second && len(right) == second &&
		left[0] == right[1] && left[1] == right[0]

	return swapped || one != other && len(left) <= 1 && len(right) <= 1
}

// middles is what is left of two words without the start and the end that they share.
func middles(one, other string) [second]string {
	start := 0
	for start < len(one) && start < len(other) && one[start] == other[start] {
		start++
	}

	end := 0
	for end < len(one)-start && end < len(other)-start &&
		one[len(one)-1-end] == other[len(other)-1-end] {
		end++
	}

	return [second]string{one[start : len(one)-end], other[start : len(other)-end]}
}
