package ide

import (
	"slices"
	"strings"
)

const (
	anttArgs   = "args"
	anttFields = "fields_of-"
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
	sought    *Target
	makers    []maker
}

// goals renames the names that the compiler makes in proofs from the names of the source.
func (r *renaming) goals(family []Target) {
	for index := range family {
		sought := &family[index]
		if r.of.files[sought.File].parsed().Lang == AnTT {
			r.arguments(sought)

			continue
		}

		scope := r.of.scope(sought.File)
		names := &goalNames{renaming: r, sought: sought, makers: nil, generated: map[string]bool{}}

		for _, one := range r.of.found.files[scope] {
			names.read(one)
		}

		for _, one := range r.of.found.files[scope] {
			if isAnTT(one.path) {
				names.proofs(one)
			}
		}
	}
}

func (g *goalNames) read(one *source) {
	file := one.parsed()

	if file.Lang == AnTT {
		for _, use := range file.Uses {
			if strings.Contains(use.Path, "::crate::") {
				g.generated[bare(use.Name)] = true
			}
		}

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

	after := depth + implWords
	if len(parts) <= after || parts[depth] != implMark || parts[depth+1] != m.typ {
		return -1
	}

	if at := slices.Index(parts[after:], m.name); at >= 0 {
		return after + at
	}

	return -1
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

	return slices.ContainsFunc(g.of.files[g.sought.File].parsed().Items, func(item Item) bool {
		return item.Kind == Impl && item.Whole.Start <= offset && offset < item.Whole.End &&
			item.Whole.Start <= one.whole.Start && one.whole.End <= item.Whole.End
	})
}

func (g *goalNames) proofs(one *source) {
	facts := g.of.facts(one)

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
		case (kind == Struct || kind == Enum) && owner.typ != "":
			g.parts(word, func(part int) bool { return part == len(owner.module)+1 })
		default:
		}
	}
}

func (g *goalNames) function(word *madeWord, owner ownership) {
	own := owner.file == g.sought.File && owner.whole == g.sought.Item.Whole

	g.parts(word, func(part int) bool {
		return own && part == owner.place || !own && part > owner.place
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

	g.parts(word, func(part int) bool { return part != owner.place && part > first })
}

// spoken is a word of a proof with what the chain of projections says before it.
type spoken struct {
	before string
	first  bool
}

// context renames what a proof of a goal calls the values it knows.
func (g *goalNames) context(word *madeWord, owned *maker) {
	said, ok := word.said()
	if !ok {
		return
	}

	switch kind := g.sought.Item.Kind; {
	case kind == Field:
		g.field(word, said)
	case g.speaks(owned, word, said):
		g.parts(word, word.named)
	default:
	}
}

// speaks is true where the proof spells the function, or a value of it, at this word.
func (g *goalNames) speaks(owned *maker, word *madeWord, said spoken) bool {
	kind := g.sought.Item.Kind
	function := kind == Func && said.first && said.before != anttArgs
	value := (kind == Param || kind == Local) && g.covers(owned) && said.binding(word.text)

	return function || value
}

// said is false for a name behind an imported module, which is no value of the proof.
func (w *madeWord) said() (spoken, bool) {
	root := w.facts.root(w.pos)
	if root < 0 {
		return spoken{before: "", first: false}, true
	}

	imported := slices.ContainsFunc(w.file.parsed().Uses, func(use Use) bool {
		return use.Name == w.facts.is(root)
	})

	return spoken{before: w.facts.is(w.pos - implWords), first: w.pos == root+implWords}, !imported
}

// binding is true where the compiler spells a parameter or a local of the function.
func (s spoken) binding(text string) bool {
	return s.first || s.before == anttArgs || strings.HasPrefix(s.before, anttLoop) ||
		strings.HasPrefix(text, anttLoop) || strings.HasPrefix(text, "after-")
}

func (g *goalNames) field(word *madeWord, said spoken) {
	fields := strings.HasPrefix(said.before, anttFields)
	if !fields && !said.first {
		return
	}

	g.parts(word, func(part int) bool {
		return fields || part > 0 && word.parts[part-1] == kwSelf
	})
}

// named is false for a part that is a word of the compiler's scheme, or a field behind self.
func (w *madeWord) named(part int) bool {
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

	return (part > 0 || len(w.parts) == 1 || !slices.Contains(scheme, w.parts[0])) &&
		(part == 0 || w.parts[part-1] != kwSelf)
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
	case ")", "}", "⦄":
		return 1
	case "(", "{", "⦃":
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
