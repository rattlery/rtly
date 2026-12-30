package ide

import (
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Rewrite is one place a rename changes. Why is empty where the place is exact.
type Rewrite struct {
	File, Text, Why string
	At              Span
}

// Renaming is the places of a rename and what its user has to hear about it.
type Renaming struct {
	Edits []Rewrite
	Notes []string
}

const (
	whyLikely  = "likely this one, but the type is not certain"
	whyGuess   = "cannot tell what this word names"
	whyInMacro = "inside a macro: names that macros make are not seen"
	whyString  = "inside a string"
)

var plainName = regexp.MustCompile(`^[\p{L}_][\p{L}\p{N}_]*$`)

// Renamable is the word at the offset and the name it stands for, if the project declares it.
func (s *Snapshot) Renamable(file string, offset int) (Span, string, bool) {
	from := s.files[key(file)]
	if from == nil {
		return Span{Start: 0, End: 0}, "", false
	}

	one := s.facts(from).site(offset)
	if one == nil {
		return Span{Start: 0, End: 0}, "", false
	}

	found := s.At(file, offset)
	span := one.at

	if strings.HasPrefix(from.text[span.Start:span.End], "r#") {
		span.Start += len("r#")
	}

	word := from.text[span.Start:span.End]
	ok := len(found) > 0 && word != kwSelf && !slices.ContainsFunc(found, func(one Target) bool {
		return !one.Local || one.Item.Name != word
	})

	return span, word, ok
}

// Rename is what giving the name at the offset a new one takes. It is false where the offset
// holds no name of the project.
func (s *Snapshot) Rename(file string, offset int, name string) (Renaming, bool) {
	span, old, ok := s.Renamable(file, offset)
	if !ok {
		return Renaming{Edits: nil, Notes: nil}, false
	}

	made := &renaming{
		of:    s,
		old:   old,
		name:  name,
		seen:  map[declaration]bool{},
		edits: nil,
		notes: nil,
	}

	found := s.At(file, span.Start)
	if proved := s.proved(found); proved != nil {
		found = proved
	}

	family := s.kin(found)

	for index := range family {
		sure := Exact
		if len(family) > 1 {
			sure = family[index].Sure
		}

		made.target(&family[index], sure)
	}

	made.goals(family)
	made.strings(family)
	made.warn(family)

	return Renaming{Edits: made.edits, Notes: made.notes}, true
}

// proved is the function whose name a proof has to carry, or nil.
func (s *Snapshot) proved(found []Target) []Target {
	if len(found) != 1 || found[0].Item.Kind != Proof {
		return nil
	}

	if functions := s.namesakes(&found[0], Func); len(functions) == 1 {
		return functions
	}

	return nil
}

// kin adds to a method of a trait, or a body an impl gives one, all that must carry its name.
func (s *Snapshot) kin(found []Target) []Target {
	s.link()

	out := slices.Clone(found)
	add := func(one Target) {
		if !slices.ContainsFunc(out, func(held Target) bool { return same(&held, &one) }) {
			out = append(out, one)
		}
	}

	for index := range found {
		sought := &found[index]
		if sought.Item.Kind != Func {
			continue
		}

		for trait, impls := range s.found.impls {
			method, ok := s.method(trait, sought.Item.Name)
			if !ok {
				continue
			}

			var bodies []Target
			for each := range impls {
				bodies = append(bodies, s.bodies(&impls[each], sought.Item.Name)...)
			}

			if !same(&method, sought) &&
				!slices.ContainsFunc(bodies, func(one Target) bool { return same(&one, sought) }) {
				continue
			}

			add(method)

			for each := range bodies {
				add(bodies[each])
			}
		}
	}

	return out
}

// method is the method of the name that the trait declares.
func (s *Snapshot) method(trait declaration, name string) (Target, bool) {
	from := s.files[trait.file]
	file := from.parsed()

	for index := range file.Items {
		held := &file.Items[index]
		if held.At.Start != trait.at {
			continue
		}

		bodies := s.bodies(&Target{
			File: trait.file, Item: *held, Package: "", Version: "",
			Local: true, Sure: Exact,
		}, name)
		if len(bodies) > 0 {
			return bodies[0], true
		}
	}

	var none Target

	return none, false
}

type renaming struct {
	of        *Snapshot
	old, name string
	seen      map[declaration]bool
	edits     []Rewrite
	notes     []string
}

func (r *renaming) add(from *source, span Span, text, why string) {
	if strings.HasPrefix(from.text[span.Start:span.End], "r#") {
		span.Start += len("r#")
	}

	place := declaration{file: from.path, at: span.Start}
	if from.pkg != "" || r.seen[place] {
		return
	}

	r.seen[place] = true
	r.edits = append(r.edits, Rewrite{File: from.path, At: span, Text: text, Why: why})
}

func doubted(sure Certainty) string {
	if sure == Exact {
		return ""
	}

	if sure == Likely {
		return whyLikely
	}

	return whyGuess
}

// target adds the declaration of one target and the places that name it.
func (r *renaming) target(sought *Target, sure Certainty) {
	r.word(r.of.files[sought.File], sought.Item.At, sought, doubted(sure))

	for _, ref := range r.of.References(*sought) {
		from := r.of.files[ref.File]
		why := doubted(max(ref.Sure, sure))

		if r.of.facts(from).inMacro(ref.At.Start) && why != "" {
			why = whyInMacro
		}

		r.word(from, ref.At, sought, why)
	}

	if sought.Item.Kind == Field {
		r.patterns(sought)
	}
}

// word renames one place, and writes a shorthand out so that its other half keeps its name.
func (r *renaming) word(from *source, span Span, sought *Target, why string) {
	facts := r.of.facts(from)
	one := facts.site(span.Start)

	if from.parsed().Lang != Rattle || one == nil {
		r.add(from, span, r.name, why)

		return
	}

	start := facts.front(one.tok)
	if facts.literal(start) == nil {
		r.add(from, span, r.name, why)

		return
	}

	field := sought.Item.Kind == Field
	if !field && r.folded(from, span, one.tok, why) || field && r.joined(from, span, one.tok, why) {
		return
	}

	r.spread(from, span, sought, one.tok, why)
}

// spread writes a shorthand out as "field: name".
func (r *renaming) spread(from *source, span Span, sought *Target, tok int, why string) {
	facts := r.of.facts(from)
	start := facts.front(tok)

	before, follows := facts.is(start-1), facts.is(tok+1)
	if before != "{" && before != "," || follows != "," && follows != "}" {
		r.add(from, span, r.name, why)

		return
	}

	if sought.Item.Kind == Field {
		r.add(from, span, r.name+": "+from.text[facts.all[start].start:span.End], why)

		return
	}

	whole := Span{Start: facts.all[start].start, End: span.End}
	r.add(from, whole, r.old+": "+from.text[whole.Start:facts.all[tok].start]+r.name, why)
}

// folded turns "other: name" back into "name" when both halves come to read the same.
func (r *renaming) folded(from *source, span Span, tok int, why string) bool {
	facts := r.of.facts(from)
	start := facts.front(tok)
	label := start - len([]string{r.name, ":"})

	if facts.is(start-1) != ":" || facts.is(label) != r.name ||
		facts.is(label-1) != "{" && facts.is(label-1) != "," {
		return false
	}

	whole := Span{Start: facts.all[label].start, End: span.End}
	r.add(from, whole, from.text[facts.all[start].start:facts.all[tok].start]+r.name, why)

	return true
}

// joined is folded for the field half.
func (r *renaming) joined(from *source, span Span, tok int, why string) bool {
	facts := r.of.facts(from)
	value := tok + len([]string{":", r.name})

	if facts.is(tok+1) != ":" || facts.is(value) != r.name ||
		facts.is(value+1) != "," && facts.is(value+1) != "}" {
		return false
	}

	r.add(from, Span{Start: span.Start, End: facts.all[value].end}, r.name, why)

	return true
}

// front steps back over the ref and mut before a binding.
func (f *facts) front(tok int) int {
	for tok > 0 && (f.is(tok-1) == kwRef || f.is(tok-1) == kwMut) {
		tok--
	}

	return tok
}

// literal is the path of the struct whose literal or pattern holds the place, or nil.
func (f *facts) literal(pos int) []string {
	walk := &walker{facts: f, open: nil, items: nil, skip: nil}
	open := f.openings()

	if pos >= len(open) || open[pos] < 0 {
		return nil
	}

	return walk.literals()[open[pos]]
}

// patterns adds the fields that a pattern takes apart under their own names.
func (r *renaming) patterns(field *Target) {
	for _, name := range r.of.paths() {
		from := r.of.files[name]
		if from.parsed().Lang != Rattle || !strings.Contains(from.text, r.old) {
			continue
		}

		facts := r.of.facts(from)
		for _, index := range facts.named[r.old] {
			r.pattern(from, &facts.sites[index], field)
		}
	}
}

func (r *renaming) pattern(from *source, held *site, field *Target) {
	one := *held
	facts := r.of.facts(from)

	if one.bind < 0 || facts.binds[one.bind].at.Start != one.at.Start {
		return
	}

	one.owner = facts.literal(facts.front(one.tok))
	if one.owner == nil {
		return
	}

	found := r.of.labelled(from, &one)
	for index := range found {
		if same(&found[index], field) {
			r.word(from, one.at, field, doubted(found[index].Sure))
		}
	}
}

// goals renames the names that the compiler makes in proofs from the name of a function.
func (r *renaming) goals(family []Target) {
	for index := range family {
		if family[index].Item.Kind != Func {
			continue
		}

		scope := r.of.scope(family[index].File)
		made := r.made(scope)

		for _, one := range r.of.found.files[scope] {
			if isAnTT(one.path) && strings.Contains(one.text, r.old+"-") {
				r.goal(one, made)
			}
		}
	}
}

// made holds the names that the proofs of a scope take from the function.
func (r *renaming) made(scope string) map[string]bool {
	made := map[string]bool{}

	for _, one := range r.of.found.files[scope] {
		if !isAnTT(one.path) {
			continue
		}

		for _, use := range one.parsed().Uses {
			if strings.Contains(use.Path, "::crate::") && strings.HasPrefix(use.Name, r.old+"-") {
				made[use.Name] = true
				made[strings.TrimSuffix(use.Name, "-goal")] = true
			}
		}
	}

	return made
}

func (r *renaming) goal(one *source, made map[string]bool) {
	for _, found := range r.of.facts(one).all {
		if made[one.text[found.start:found.end]] {
			r.add(one, Span{Start: found.start, End: found.start + len(r.old)}, r.name, "")
		}
	}
}

// strings lists the name where a string spells it. Nothing changes there unasked.
func (r *renaming) strings(family []Target) {
	whole := regexp.MustCompile(
		`(^|[^\p{L}\p{N}_])(` + regexp.QuoteMeta(r.old) + `)($|[^\p{L}\p{N}_])`)

	for index := range family {
		sought := &family[index]
		local := sought.Item.Kind == Local || sought.Item.Kind == Param

		for _, one := range r.of.found.files[r.of.scope(sought.File)] {
			if isAnTT(one.path) || local && one.path != sought.File ||
				!strings.Contains(one.text, r.old) {
				continue
			}

			within := Span{Start: 0, End: len(one.text)}
			if held := one.parsed().Enclosing(sought.Item.At.Start); local && held != nil {
				within = held.Whole
			}

			r.spelt(one, within, whole)
		}
	}
}

func (r *renaming) spelt(one *source, within Span, whole *regexp.Regexp) {
	for _, found := range lex(one.text[within.Start:within.End]) {
		if found.class != literal {
			continue
		}

		start := within.Start + found.start
		text := one.text[start : within.Start+found.end]

		for _, match := range whole.FindAllStringSubmatchIndex(text, -1) {
			// The second group is the name.
			name := Span{Start: start + match[4], End: start + match[5]}
			r.add(one, name, r.name, whyString)
		}
	}
}

// warn says what the new name may break. It never stops the rename.
func (r *renaming) warn(family []Target) {
	if keyword(r.name) || !plainName.MatchString(r.name) {
		r.notes = append(r.notes, r.name+" is a keyword or not a name: rtly check will not take it")
	}

	for index := range family {
		sought := &family[index]
		if r.taken(sought) {
			r.note(r.name + " is already a name here: the two may clash")
		}

		if sought.Item.Public {
			r.note(r.old + " is public: packages that use it will break")
		}

		for _, one := range r.of.found.files[r.of.scope(sought.File)] {
			if len(r.of.outline(one).macros) > 0 {
				r.note("names that macros make are not seen")
			}
		}
	}
}

func (r *renaming) note(text string) {
	if !slices.Contains(r.notes, text) {
		r.notes = append(r.notes, text)
	}
}

func (r *renaming) taken(sought *Target) bool {
	if sought.Item.Kind == Local || sought.Item.Kind == Param {
		return slices.ContainsFunc(r.of.Visible(sought.File, sought.Item.At.Start),
			func(one Target) bool { return one.Item.Name == r.name })
	}

	return slices.ContainsFunc(r.of.files[sought.File].parsed().Items, func(item Item) bool {
		return item.Name == r.name && item.Container == sought.Item.Container
	})
}

// Fix is one way out of a name that stands for nothing: the text to put at the span.
type Fix struct {
	Title, Text string
	At          Span
}

const maxFixes = 5

// Fixes offers the imports that a name lacks, and the names one slip away from it.
func (s *Snapshot) Fixes(file string, offset int) []Fix {
	from := s.files[key(file)]
	if from == nil || from.parsed().Lang != Rattle {
		return nil
	}

	one := s.facts(from).site(offset)
	if one == nil || one.role == declares {
		return nil
	}

	found, why := s.answer(from, one)
	if len(found) > 0 || why == whyBuiltin || why == whyStandard || why == whyMacro {
		return nil
	}

	word := from.text[one.at.Start:one.at.End]
	if out := s.imports(from, word, one.at.End); len(out) > 0 {
		return out
	}

	return s.near(from, word, one.at)
}

func (s *Snapshot) imports(from *source, word string, offset int) []Fix {
	var out []Fix

	for _, offered := range s.Complete(from.parsed(), offset) {
		if offered.Label == word && offered.Use != nil {
			out = append(out, Fix{
				Title: "Add " + strings.TrimSpace(offered.Use.Text), Text: offered.Use.Text,
				At: Span{Start: offered.Use.At, End: offered.Use.At},
			})
		}
	}

	return out
}

func (s *Snapshot) near(from *source, word string, span Span) []Fix {
	var out []Fix

	for _, offered := range s.Complete(from.parsed(), span.Start) {
		if offered.Use == nil && !offered.Keyword && !offered.Snippet &&
			len(out) < maxFixes && oneAway(word, offered.Label) {
			out = append(
				out,
				Fix{Title: "Change to " + offered.Label, Text: offered.Label, At: span},
			)
		}
	}

	return out
}

// Move is what the mod and use lines need when a source file takes another name or place.
func (s *Snapshot) Move(old, renamed string) Renaming {
	out := Renaming{Edits: nil, Notes: nil}

	from := s.files[key(old)]
	if from == nil || from.pkg != "" || filepath.Ext(old) != filepath.Ext(renamed) {
		return out
	}

	s.index()

	next, follows := movedTo(from, renamed)
	if !follows {
		return out
	}

	was, now := split(from.module), split(next)
	scope := s.scope(from.path)

	mod, ok := s.declared(scope, from.module)
	if !ok {
		out.Notes = append(out.Notes, "no mod line declares "+was.name+": nothing else to change")

		return out
	}

	made := &renaming{
		of: s, old: was.name, name: now.name, seen: map[declaration]bool{}, edits: nil, notes: nil,
	}
	holder := s.files[mod.File]
	sibling := was.above == now.above

	if sibling {
		made.add(holder, mod.Item.At, now.name, "")
	} else {
		made.redeclare(holder, &mod.Item, place{scope: scope, module: now.above})
	}

	made.follow(&mod, from.module, next)

	if !sibling && strings.Contains(from.text, kwSuper+"::") {
		made.note(path.Base(renamed) + " has super:: paths: check them after the move")
	}

	return Renaming{Edits: made.edits, Notes: made.notes}
}

// follow rewrites every path that names the moved module.
func (r *renaming) follow(mod *Target, module, next string) {
	sibling := split(module).above == split(next).above

	for _, ref := range r.of.References(*mod) {
		if sibling {
			r.add(r.of.files[ref.File], ref.At, r.name, doubted(ref.Sure))
		} else {
			r.path(r.of.files[ref.File], ref.At, next, doubted(ref.Sure))
		}
	}
}

// movedTo is the module a file becomes under its new name, if its mod lines can follow.
func movedTo(from *source, renamed string) (string, bool) {
	inside, ok := strings.CutPrefix(filepath.ToSlash(key(renamed)), crateOf(from.path)+"/")
	next := moduleOf(inside)

	return next, ok && strings.HasPrefix(inside, "src/") && next != from.module &&
		from.module != "" && next != "" && !strings.HasPrefix(next, from.module+"::")
}

// declared is the mod line of a module.
func (s *Snapshot) declared(scope, module string) (Target, bool) {
	items := s.items(scope, module)
	for index := range items {
		if items[index].Item.Kind == Module {
			return items[index], true
		}
	}

	var none Target

	return none, false
}

type parted struct{ above, name string }

func split(module string) parted {
	above, name, cut := strings.CutLast(module, "::")
	if !cut {
		return parted{above: "", name: module}
	}

	return parted{above: above, name: name}
}

// redeclare takes the mod line out of one file and writes it into the file of the new parent.
func (r *renaming) redeclare(holder *source, mod *Item, parent place) {
	start := strings.LastIndexByte(holder.text[:mod.Whole.Start], '\n') + 1
	end := mod.Whole.End

	if newline := strings.IndexByte(holder.text[end:], '\n'); newline >= 0 {
		end += newline + 1
	}

	line := "mod " + r.name + ";\n"
	if mod.Public || parent.module != "" {
		line = "pub " + line
	}

	r.edits = append(r.edits,
		Rewrite{File: holder.path, At: Span{Start: start, End: end}, Text: "", Why: ""})

	found := r.of.found.modules[parent]
	if len(found) == 0 {
		r.note("no file holds module " + parent.module + ": declare mod " + r.name + " there")

		return
	}

	r.edits = append(r.edits,
		Rewrite{File: found[0].path, At: Span{Start: 0, End: 0}, Text: line, Why: ""})
}

// path rewrites one path that goes through the moved module.
func (r *renaming) path(from *source, span Span, next, why string) {
	facts := r.of.facts(from)

	one := facts.site(span.Start)
	if one == nil {
		return
	}

	start := one.tok
	for facts.is(start-1) == "::" && facts.isWord(start-2) { //nolint:mnd // the word before the sign
		start -= 2
	}

	head := facts.is(start)
	imported := slices.ContainsFunc(from.parsed().Uses, func(use Use) bool {
		return use.Name == head && use.Path != head
	})

	switch {
	case head == kwCrate, head == kwSelf, head == kwSuper:
		head = kwCrate
	case r.of.found.crates[head] != "" && start != one.tok:
	case imported:
		return
	default:
		head = kwCrate
	}

	r.add(from, Span{Start: facts.all[start].start, End: span.End}, head+"::"+next, why)
}
