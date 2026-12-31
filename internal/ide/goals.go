package ide

import (
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const (
	anttArgs   = "args"
	anttNew    = "new"
	anttOld    = "old"
	anttResult = "result"
	anttValue  = "value"
	anttFields = "fields_of-"
	anttRanges = "ranges"
	implMark   = "impl"
	implWords  = 2
)

// maker is a function that the compiler names goals after.
type maker struct {
	file, name, typ string
	module          []string
	whole           Span
}

// ownership is the function a generated name is made from, and the place of its name in it.
type ownership struct {
	*maker

	place int
}

// madeWord is a word of a proof, split where the compiler joins names.
type madeWord struct {
	file  *source
	facts *facts
	text  string
	parts []string
	pos   int
}

// goalNames renames, in the proofs of one scope, the parts of the compiler's names that come
// from one target.
type goalNames struct {
	*renaming

	generated map[string]bool
	aliases   map[string]string
	mentioned map[string]bool
	sought    *Target
	makers    []maker
}

// goals renames the names that the compiler makes in proofs from the names of the source.
func (r *renaming) goals(family []Target) {
	scopes := map[string]bool{}

	for index := range family {
		sought := &family[index]
		if r.of.files[sought.File].parsed().Lang == AnTT {
			r.arguments(sought)

			continue
		}

		scope := r.of.scope(sought.File)
		scopes[scope] = true
		names := &goalNames{
			renaming: r, sought: sought, makers: nil,
			generated: map[string]bool{}, aliases: nil, mentioned: map[string]bool{},
		}

		for _, one := range r.of.found.files[scope] {
			names.read(one)
		}

		for _, one := range r.of.found.files[scope] {
			if isAnTT(one.path) {
				names.proofs(one)
			}
		}
	}

	r.behind(scopes)
}

// behind says where a proof still spells the old name inside a name of the compiler, or behind a
// value, so that nothing breaks unsaid.
func (r *renaming) behind(scopes map[string]bool) {
	count, first, files := 0, "", map[string]bool{}

	for _, scope := range slices.Sorted(maps.Keys(scopes)) {
		for _, one := range r.of.found.files[scope] {
			if !isAnTT(one.path) || one.pkg != "" || !strings.Contains(one.text, r.old) {
				continue
			}

			for _, at := range r.kept(one) {
				count++
				files[one.path] = true

				if first == "" {
					first = lineOf(one, at)
				}
			}
		}
	}

	if count > 0 {
		r.note(fmt.Sprintf("%s is still spelt in %d places of %d proof files, inside names that "+
			"the compiler makes: check the proofs, starting at %s", r.old, count, len(files), first))
	}
}

// lineOf is the file, from its folder on, and the line.
func lineOf(one *source, at int) string {
	name := path.Join(filepath.Base(filepath.Dir(one.path)), filepath.Base(one.path))

	return name + " line " + strconv.Itoa(1+strings.Count(one.text[:at], "\n"))
}

// kept lists where one proof file spells the old name as a part of a longer word or behind a dot,
// and no edit changes it.
func (r *renaming) kept(one *source) []int {
	var out []int

	facts := r.of.facts(one)

	for pos := range facts.all {
		if !facts.isWord(pos) {
			continue
		}

		parts := strings.Split(facts.is(pos), "-")
		word := madeWord{file: one, facts: facts, text: facts.is(pos), parts: parts, pos: pos}

		if len(parts) == 1 &&
			(!word.dotted() || strings.IndexFunc(facts.is(facts.root(pos)), unicode.IsUpper) == 0) ||
			compared(parts) {
			continue
		}

		start := facts.start(pos)
		for _, part := range parts {
			if part == r.old && !r.seen[declaration{file: one.path, at: start}] {
				out = append(out, start)
			}

			start += len(part) + 1
		}
	}

	return out
}

func (g *goalNames) read(one *source) {
	file := one.parsed()

	if file.Lang == AnTT {
		g.imported(one)

		return
	}

	var module []string
	if one.module != "" {
		module = strings.Split(one.module, "::")
	}

	for index := range file.Items {
		if item := &file.Items[index]; item.Kind == Func && !item.Test {
			g.makers = append(g.makers, maker{
				file:   one.path,
				module: module,
				name:   item.Name,
				typ:    item.Container,
				whole:  item.Whole,
			})
		}
	}
}

// imported notes the names that the file takes from the modules the compiler writes.
func (g *goalNames) imported(one *source) {
	for _, use := range one.parsed().Uses {
		if strings.Contains(use.Path, "::crate::needs::") ||
			strings.Contains(use.Path, "::crate::given::") {
			g.generated[bare(use.Name)] = true
		}
	}

	facts := g.of.facts(one)
	aliases := facts.aliases()

	for pos := range facts.all {
		if root := facts.root(pos); root >= 0 {
			module := aliases[facts.is(root)]
			if strings.HasSuffix(module, ".crate.needs") ||
				strings.HasSuffix(module, ".crate.given") {
				g.generated[bare(facts.is(pos))] = true
			}
		}
	}
}

// aliases are the names that "use a.b.c as d" lines give to modules.
func (w *words) aliases() map[string]string {
	out := map[string]string{}

	for _, held := range w.blocks() {
		pos := held.first
		for pos < held.last && anttModifier(w.is(pos)) {
			pos++
		}

		if w.is(pos) != kwUse {
			continue
		}

		var module []string

		for pos++; pos < held.last && w.isWord(pos); pos += implWords {
			module = append(module, w.is(pos))
			if w.is(pos+1) != "." {
				break
			}
		}

		if at := w.find(pos+1, held.last, "as"); at < held.last-1 {
			out[w.is(at+1)] = strings.Join(module, ".")
		}
	}

	return out
}

func bare(name string) string {
	return strings.TrimSuffix(strings.TrimSuffix(name, "-goal"), anttGiven)
}

func (g *goalNames) owner(parts []string) ownership {
	found := ownership{maker: nil, place: 0}

	for index := range g.makers {
		one := &g.makers[index]

		held := one.place(parts)
		if held >= 0 && (found.maker == nil || len(one.module) > len(found.module)) {
			found = ownership{maker: one, place: held}
		}
	}

	return found
}

func (m *maker) place(parts []string) int {
	depth := len(m.module)
	if len(parts) <= depth || !slices.Equal(parts[:depth], m.module) {
		return -1
	}

	if m.typ == "" {
		if parts[depth] == m.name {
			return depth
		}

		return -1
	}

	after := m.body(parts, depth)
	if after < 0 {
		return -1
	}

	if at := slices.Index(parts[after:], m.name); at >= 0 {
		return after + at
	}

	return -1
}

// body is where the name of a method starts: behind "impl-Type" or "impl-Trait-for-Type".
func (m *maker) body(parts []string, depth int) int {
	after := depth + implWords
	if len(parts) <= after || parts[depth] != implMark {
		return -1
	}

	if parts[depth+1] == m.typ {
		return after
	}

	after += implWords
	if len(parts) <= after || parts[after-implWords] != kwFor || parts[after-1] != m.typ {
		return -1
	}

	return after
}

// covers is true where the goals of the function may spell the local: its own, or one of the impl
// around it.
func (g *goalNames) covers(one *maker) bool {
	if one.file != g.sought.File {
		return false
	}

	offset := g.sought.Item.At.Start
	if one.whole.Start <= offset && offset < one.whole.End {
		return true
	}

	items := g.of.files[g.sought.File].parsed().Items
	around := func(kind Kind, held Span) bool {
		return slices.ContainsFunc(items, func(item Item) bool {
			return item.Kind == kind && item.Whole.Start <= offset && offset < item.Whole.End &&
				item.Whole.Start <= held.Start && held.End <= item.Whole.End
		})
	}

	// A name of another function of the impl is no local of this one.
	return around(Impl, one.whole) && !around(Func, Span{Start: offset, End: offset})
}

func (g *goalNames) proofs(one *source) {
	facts := g.of.facts(one)
	g.aliases = facts.aliases()

	for _, held := range facts.blocks() {
		var owned *maker

		if name := facts.subject(held); name >= 0 && g.generated[bare(facts.is(name))] {
			owned = g.owner(strings.Split(bare(facts.is(name)), "-")).maker
		}

		for pos := held.first; pos < held.last; pos++ {
			if !facts.isWord(pos) {
				continue
			}

			word := madeWord{
				file: one, facts: facts, text: facts.is(pos),
				parts: strings.Split(facts.is(pos), "-"), pos: pos,
			}

			switch {
			case g.generated[bare(word.text)]:
				g.goalName(&word)
			case g.sought.Item.Kind == Field:
				g.field(&word, owned)
			case owned != nil:
				g.context(&word, owned)
			default:
			}
		}
	}
}

// goalName renames the parts of the name of a goal.
func (g *goalNames) goalName(word *madeWord) {
	if owner := g.owner(word.parts); owner.maker != nil {
		switch kind := g.sought.Item.Kind; {
		case kind == Func:
			g.function(word, owner)
		case kind == Param || kind == Local:
			g.value(word, owner)
		case kind == Field && g.reads(owner.maker):
			g.parts(word, func(part int) bool { return part > owner.place })
		default:
			g.impl(word, owner)
		}
	}
}

// impl renames the type in the name of a goal of one of its methods.
func (g *goalNames) impl(word *madeWord, owner ownership) {
	kind := g.sought.Item.Kind
	if (kind == Struct || kind == Enum) && owner.typ != "" {
		g.parts(word, func(part int) bool { return part == len(owner.module)+1 })
	}
}

func (g *goalNames) function(word *madeWord, owner ownership) {
	own := owner.file == g.sought.File && owner.whole == g.sought.Item.Whole

	g.parts(word, func(part int) bool {
		return own && part == owner.place || part > owner.place
	})
}

func (g *goalNames) value(word *madeWord, owner ownership) {
	if !g.covers(owner.maker) {
		return
	}

	first := len(owner.module)
	if owner.typ != "" {
		first += implWords - 1
	}

	offset := g.sought.Item.At.Start
	inside := owner.whole.Start <= offset && offset < owner.whole.End

	g.parts(word, func(part int) bool {
		return part > owner.place || !inside && part > first && part < owner.place
	})
}

// spoken is a word of a proof with what the chain of projections says before it.
type spoken struct {
	before string
	first  bool
}

// context renames what a proof of a goal calls the values it knows.
func (g *goalNames) context(word *madeWord, owned *maker) {
	said, ok := g.said(word)
	if ok && g.speaks(owned, word, said) {
		g.parts(word, func(part int) bool { return g.named(owned, word, part) })
	}
}

// speaks is true where the proof spells the function, or a value of it, at this word.
func (g *goalNames) speaks(owned *maker, word *madeWord, said spoken) bool {
	kind := g.sought.Item.Kind
	function := kind == Func && said.first && said.before != anttArgs
	value := (kind == Param || kind == Local) && g.covers(owned) && said.binding(word.text)

	return function || value
}

// said is false for a module alias and a name behind one, which are no values of the proof.
func (g *goalNames) said(word *madeWord) (spoken, bool) {
	root := word.facts.root(word.pos)
	if root > 0 && g.anonymous(word, word.facts.is(root)) {
		return spoken{before: "", first: false}, false
	}

	if root < 0 {
		_, alias := g.aliases[word.text]

		return spoken{before: "", first: false}, !alias || word.facts.is(word.pos+1) != "."
	}

	name := word.facts.is(root)
	_, alias := g.aliases[name]
	imported := alias || slices.ContainsFunc(word.file.parsed().Uses, func(use Use) bool {
		return use.Name == name
	})

	return spoken{
		before: word.facts.is(word.pos - implWords), first: word.pos == root+implWords,
	}, !imported
}

// anonymous is true where the word hangs on the name of a "(λ x. …)", which holds a value of a
// spec, and a spec has a field of the old name.
func (g *goalNames) anonymous(word *madeWord, name string) bool {
	facts := word.facts

	for pos := word.pos - 1; pos > 1; pos-- {
		if facts.is(pos) == name && facts.is(pos-1) == "λ" &&
			facts.is(pos-len([]string{"(", "λ"})) == "(" &&
			facts.after(pos-len([]string{"(", "λ"})) > word.pos {
			return g.of.proofRecordHas(g.of.scope(g.sought.File), g.old)
		}
	}

	return false
}

// binding is true where the compiler spells a parameter or a local of the function.
func (s spoken) binding(text string) bool {
	return s.first || s.before == anttArgs || strings.HasPrefix(s.before, anttRanges) ||
		strings.HasPrefix(s.before, anttLoop) || strings.HasPrefix(text, anttLoop) ||
		strings.HasPrefix(text, "after-") || text != anttValue &&
		slices.ContainsFunc([]string{"after-", "if-", "match-"}, func(branch string) bool {
			return strings.HasPrefix(s.before, branch)
		})
}

// named is false for a word of the compiler's scheme, the call of a method that is not the one
// renamed, and a field behind self.
func (g *goalNames) named(owned *maker, word *madeWord, part int) bool {
	scheme := []string{
		"after",
		"borrow",
		"element",
		"end",
		"fields_of",
		"if",
		"loop",
		"match",
		"not",
	}

	switch {
	case part > 0:
		return word.parts[part-1] != kwSelf
	case len(word.parts) == 1:
		return g.sought.Item.Kind != Func || !g.elsewhere(owned)
	case compared(word.parts) || slices.Contains(scheme, word.parts[0]):
		return false
	default:
		suffix := []string{"is", "is_char", "items", "facts", "length", "measure", "test"}

		return slices.Contains(suffix, word.parts[1]) || !g.elsewhere(owned)
	}
}

// compared is true of "value-is" and "value-2-is".
func compared(parts []string) bool {
	last := len(parts) - 1

	return parts[0] == anttValue && parts[last] == "is" &&
		!slices.ContainsFunc(parts[1:last], func(part string) bool {
			return strings.Trim(part, "0123456789") != ""
		})
}

// elsewhere is true where the function calls something of the old name, and no such call is one
// that this rename changes. A proof then names the other one's result by it.
func (g *goalNames) elsewhere(one *maker) bool {
	if one == nil {
		return false
	}

	facts := g.of.facts(g.of.files[one.file])
	called := false

	for pos := range facts.all {
		start := facts.start(pos)
		if start < one.whole.Start || start >= one.whole.End || facts.is(pos) != g.old ||
			facts.is(pos+1) != "(" || facts.is(pos-1) == "fn" {
			continue
		}

		if g.seen[declaration{file: one.file, at: start}] {
			return false
		}

		called = true
	}

	return called
}

// has is true where the function spells the old name between signs that pass.
func (g *goalNames) has(one *maker, pass func(before, after string) bool) bool {
	facts := g.of.facts(g.of.files[one.file])
	for pos := range facts.all {
		at := facts.start(pos)
		if at >= one.whole.Start && at < one.whole.End && facts.is(pos) == g.old &&
			pass(facts.is(pos-1), facts.is(pos+1)) {
			return true
		}
	}

	return false
}

// local is true where the function has a parameter or a local of the old name.
func (g *goalNames) local(one *maker) bool {
	facts := g.of.facts(g.of.files[one.file])

	return slices.ContainsFunc(facts.bound[g.old], func(index int) bool {
		at := facts.binds[index].at.Start

		return one.whole.Start <= at && at < one.whole.End
	})
}

// reads is true where the function reads the old name as a field, and nothing else has the name.
func (g *goalNames) reads(one *maker) bool {
	read := func(before, after string) bool { return before == "." && after != "(" }

	return g.has(one, read) && !g.local(one)
}

// field renames a field where a proof or a spec spells it.
func (g *goalNames) field(word *madeWord, owned *maker) {
	said, ok := g.said(word)
	if !ok {
		return
	}

	g.spelled(word, owned, strings.HasPrefix(said.before, anttFields))

	if g.projects(word, owned, said) {
		start := word.facts.start(word.pos)
		g.add(word.file, Span{Start: start, End: start + len(g.old)}, g.name, "")
	}
}

// spelled renames the field where it is a part of a name that the compiler makes.
func (g *goalNames) spelled(word *madeWord, owned *maker, fields bool) {
	made := owned != nil && len(word.parts) > 1 && g.reads(owned)
	first := made && !g.elsewhere(owned)

	g.parts(word, func(part int) bool {
		if part > 0 {
			return fields || made || word.parts[part-1] == kwSelf
		}

		return fields || first
	})
}

// projects is true of ".field" and of a label of a record, where only one struct has the field.
func (g *goalNames) projects(word *madeWord, owned *maker, said spoken) bool {
	dotted := word.dotted()

	if len(word.parts) != 1 || word.text != g.old || !dotted && !word.label() ||
		!g.unmistakable(word) {
		return false
	}

	return !dotted || g.hangs(owned, said)
}

// hangs is false for a field of the arguments, and for what the function itself calls so.
func (g *goalNames) hangs(owned *maker, said spoken) bool {
	if said.before == anttArgs || strings.HasPrefix(said.before, anttRanges) {
		return false
	}

	return owned == nil || !said.first || !g.local(owned) && !g.elsewhere(owned)
}

// unmistakable is true of a name that only this field can be: no word of the compiler's, and no
// field of another struct.
func (g *goalNames) unmistakable(word *madeWord) bool {
	compiler := []string{
		anttArgs, "is", anttNew, anttNow, anttOld, anttResult, kwSelf, "target", anttValue,
	}

	return !slices.Contains(compiler, g.old) && g.sole() && g.mentions(word) &&
		!g.of.proofRecordHas(g.of.scope(g.sought.File), g.old)
}

// dotted is true of ".word" behind a value.
func (w *madeWord) dotted() bool {
	facts, pos := w.facts, w.pos

	return facts.is(pos-1) == "." && facts.joined(pos-1, pos) && facts.joined(pos-implWords, pos-1)
}

// label is true of a label of a record.
func (w *madeWord) label() bool { return w.facts.labelled(w.pos) && w.facts.recorded(w.pos) }

// sole is true where no other struct of the crate has a field of the old name.
func (g *goalNames) sole() bool {
	for _, one := range g.of.found.files[g.of.scope(g.sought.File)] {
		if isAnTT(one.path) {
			continue
		}

		if slices.ContainsFunc(one.parsed().Items, func(item Item) bool {
			return item.Kind == Field && item.Name == g.old &&
				item.Container != g.sought.Item.Container
		}) {
			return false
		}
	}

	return true
}

// mentions is true where the file spells a holder of the field, alone or inside a longer name.
func (g *goalNames) mentions(word *madeWord) bool {
	found, seen := g.mentioned[word.file.path]
	if seen {
		return found
	}

	holders := g.holders()

	for pos := range word.facts.all {
		parts := strings.Split(word.facts.is(pos), "-")
		if slices.ContainsFunc(parts, func(part string) bool { return holders[part] }) {
			found = true

			break
		}
	}

	g.mentioned[word.file.path] = found

	return found
}

// holders are the struct of the field and the functions whose signature has it.
func (g *goalNames) holders() map[string]bool {
	held := g.sought.Item.Container
	out := map[string]bool{held: true}

	for _, one := range g.of.found.files[g.of.scope(g.sought.File)] {
		if isAnTT(one.path) {
			continue
		}

		items := one.parsed().Items
		for index := range items {
			item := &items[index]

			words := strings.FieldsFunc(item.Signature, func(sign rune) bool {
				return sign != '_' && !unicode.IsLetter(sign) && !unicode.IsDigit(sign)
			})
			if item.Kind == Func && slices.Contains(words, held) {
				out[item.Name] = true
			}
		}
	}

	return out
}

// proofRecordHas is true where a record that a spec or a proof declares has a field of the name.
func (s *Snapshot) proofRecordHas(scope, name string) bool {
	return slices.ContainsFunc(s.found.files[scope], func(one *source) bool {
		if !isAnTT(one.path) {
			return false
		}

		facts := s.facts(one)

		return slices.ContainsFunc(facts.blocks(), func(held block) bool {
			where := facts.find(held.first, held.last, kwWhere)
			if where == held.last || facts.find(held.first, where, recordWord) == where {
				return false
			}

			for pos := where + 1; pos < held.last-1; pos++ {
				if facts.is(pos) == name && facts.is(pos+1) == ":" {
					return true
				}
			}

			return false
		})
	})
}

// recorded is true where the brace around the label follows the word record.
func (w *words) recorded(pos int) bool {
	depth := 0

	for spot := pos - 1; spot > 0; spot-- {
		switch w.is(spot) {
		case "}":
			depth++
		case "{":
			if depth == 0 {
				return w.is(spot-1) == recordWord
			}

			depth--
		default:
		}
	}

	return false
}

// parts renames the parts of the word that are the old name and pass.
func (g *goalNames) parts(word *madeWord, pass func(int) bool) {
	start := word.facts.start(word.pos)

	for index, part := range word.parts {
		if part == g.old && pass(index) {
			g.add(word.file, Span{Start: start, End: start + len(part)}, g.name, "")
		}

		start += len(part) + 1
	}
}

// root is the place of the word that a chain of projections starts at, or -1 for a word that
// hangs on no dot.
func (w *words) root(pos int) int {
	start := pos
	for w.is(start-1) == "." && w.joined(start-1, start) && w.joined(start-implWords, start-1) {
		start -= implWords
	}

	if start == pos {
		return -1
	}

	return start
}

// within is true of a name behind a dot or inside a longer word, where a reserved word is a name.
func (f *facts) within(at Span) bool {
	token := f.at(at.Start+1) - 1

	return f.root(token) >= 0 || f.start(token) != at.Start || f.stop(token) != at.End
}

// arguments renames the labels that give a value to an implicit binder of a signature.
func (r *renaming) arguments(sought *Target) {
	owner := r.of.facts(r.of.files[sought.File]).signature(sought.Item.At.Start)
	if owner == "" {
		return
	}

	for _, one := range r.of.found.files[r.of.scope(sought.File)] {
		if !isAnTT(one.path) {
			continue
		}

		facts := r.of.facts(one)
		for pos := range facts.all {
			if facts.is(pos) == r.old && facts.labelled(pos) && facts.is(pos-1) != ";" &&
				facts.head(pos-1) == owner {
				r.add(one, Span{Start: facts.start(pos), End: facts.stop(pos)}, r.name, "")
			}
		}
	}
}

// signature is the name whose signature binds the word at the offset, or empty.
func (f *facts) signature(offset int) string {
	for _, held := range f.blocks() {
		name := f.subject(held)
		if name < 0 || offset < f.start(held.first) || offset >= f.stop(held.last-1) {
			continue
		}

		colon, body := f.typed(held, name)
		if colon >= 0 && offset > f.start(colon) && (body >= held.last || offset < f.start(body)) {
			return f.is(name)
		}
	}

	return ""
}

// head is the word that the arguments around the bracket are given to.
func (w *words) head(bracket int) string {
	pos, depth := bracket-1, 0

	for ; pos >= 0; pos-- {
		step := w.nesting(pos, depth)
		depth += step

		switch {
		case depth > 0 || step < 0:
		case w.stops(pos):
			return w.is(pos + 1)
		case w.margin(pos):
			return w.is(pos)
		default:
		}
	}

	return ""
}

// nesting is how a lexeme read from the right changes the depth of brackets.
func (w *words) nesting(pos, depth int) int {
	switch w.is(pos) {
	case ")", "]", "}", "⦄":
		return 1
	case "(", "[", "{", "⦃":
		if depth > 0 {
			return -1
		}

		return 0
	default:
		return 0
	}
}

// stops is true of a sign that ends the reach of an application.
func (w *words) stops(pos int) bool {
	switch w.is(pos) {
	case ".":
		return !w.joined(pos, pos+1)
	case "(", "{", "⦃", "[", "=", "→", ";", ",", ":", "|", "↦", "⟨", kwLet, "in":
		return true
	default:
		return false
	}
}
