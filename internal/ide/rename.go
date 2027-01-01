package ide

import (
	"cmp"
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

// Renaming is the places of a rename and what its user has to hear about it. Refused says
// why nothing can be renamed.
type Renaming struct {
	Refused string
	Edits   []Rewrite
	Notes   []string
}

const (
	whyLikely  = "likely this one, but the type is not certain"
	whyGuess   = "cannot tell what this word names"
	whyInMacro = "inside a macro: names that macros make are not seen"
	whyString  = "inside a string"
)

var spelledWord = regexp.MustCompile(`[\p{L}\p{N}_]+`)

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

// Undefined says why the word at the offset keeps its name when the project does not define it,
// or is empty.
func (s *Snapshot) Undefined(file string, offset int) string {
	from := s.files[key(file)]
	if from == nil {
		return ""
	}

	one := s.facts(from).site(offset)
	if one == nil || slices.ContainsFunc(s.At(file, offset), func(found Target) bool {
		return found.Local
	}) {
		return ""
	}

	word := strings.TrimPrefix(from.text[one.at.Start:one.at.End], "r#")
	if word == "" || word == kwSelf {
		return ""
	}

	return "rtly cannot find where " + word + " is defined in this project: nothing is renamed"
}

// Rename is what giving the name at the offset a new one takes. It is false where the offset
// holds no name of the project.
func (s *Snapshot) Rename(file string, offset int, name string) (Renaming, bool) {
	span, old, ok := s.Renamable(file, offset)
	if !ok {
		why := s.Undefined(file, offset)

		return Renaming{Refused: why, Edits: nil, Notes: nil}, why != ""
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
		made.target(&family[index], family[index].Sure)
	}

	made.unread(family)
	made.goals(family)
	made.strings(family)

	if why := made.refusal(family); why != "" {
		return Renaming{
			Refused: why + ": nothing is renamed, pick another name",
			Edits:   nil, Notes: nil,
		}, true
	}

	made.warn(family)

	return Renaming{Refused: "", Edits: made.edits, Notes: made.notes}, true
}

// proved is the function whose name a proof has to carry, or nil.
func (s *Snapshot) proved(found []Target) []Target {
	if len(found) != 1 || found[0].Item.Kind != Proof {
		return nil
	}

	if functions := s.namesakes(&found[0], Func); len(functions) == 1 && !functions[0].Item.Test {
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
	if from.pkg != "" || r.seen[place] || isAnTT(from.path) && r.standard(from, span) {
		return
	}

	r.seen[place] = true
	r.edits = append(r.edits, Rewrite{File: from.path, At: span, Text: text, Why: why})
}

// standard is true where the place is, or names, what a proof takes from the standard library.
func (r *renaming) standard(from *source, span Span) bool {
	bare := span.Start == 0 || from.text[span.Start-1] != '.'

	return slices.ContainsFunc(from.parsed().Uses, func(use Use) bool {
		if !strings.HasPrefix(use.Path, "std::") {
			return false
		}

		aliased := strings.HasPrefix(strings.TrimLeft(from.text[use.At.End:], " "), "as ")

		return use.At.Start == span.Start || bare && !aliased && use.Name == r.old
	})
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
		r.invariants(sought)
	}
}

// invariants renames a field where a ghost block of its struct spells it bare.
func (r *renaming) invariants(sought *Target) {
	from := r.of.files[sought.File]
	items := from.parsed().Items

	for index := range items {
		if item := &items[index]; item.Kind == Struct && item.Name == sought.Item.Container {
			r.ghosts(from, item.Body)
		}
	}
}

func (r *renaming) ghosts(from *source, body Span) {
	facts := r.of.facts(from)
	end := facts.at(body.End)

	for pos := facts.at(body.Start + 1); pos < end; pos++ {
		if facts.is(pos) != kwGhost {
			continue
		}

		open := facts.find(pos, end, "{", ",")
		if facts.is(open) != "{" {
			continue
		}

		for pos = open + 1; pos < facts.after(open)-1; pos++ {
			if facts.is(pos) == r.old && facts.is(pos-1) != "." {
				r.add(from, Span{Start: facts.start(pos), End: facts.stop(pos)}, r.name, "")
			}
		}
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
	walk := &walker{facts: f, items: nil, dots: nil, aliases: nil, open: nil, skip: nil, spare: nil}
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

// strings lists the name where a string spells it. Nothing changes there unasked.
func (r *renaming) strings(family []Target) {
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

			r.spelt(one, within)
		}
	}
}

func (r *renaming) spelt(one *source, within Span) {
	for _, found := range lex(one.text[within.Start:within.End]) {
		if found.class != literal {
			continue
		}

		start := within.Start + found.start

		for _, match := range spelledWord.FindAllStringIndex(one.text[start:within.Start+found.end], -1) {
			name := Span{Start: start + match[0], End: start + match[1]}
			if one.text[name.Start:name.End] == r.old {
				r.add(one, name, r.name, whyString)
			}
		}
	}
}

// warn says what the new name may break. It never stops the rename.
func (r *renaming) warn(family []Target) {
	for index := range family {
		sought := &family[index]
		if r.taken(sought) {
			r.note(r.name + " is already a name here: the two may clash")
		}

		r.fileStays(&sought.Item)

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

// unread lists the record labels of a contract whose struct nothing tells.
func (r *renaming) unread(family []Target) {
	for index := range family {
		sought := &family[index]
		if sought.Item.Kind != Field {
			continue
		}

		for _, one := range r.of.found.files[r.of.scope(sought.File)] {
			if one.parsed().Lang != Rattle {
				continue
			}

			facts := r.of.facts(one)
			for _, at := range facts.named[r.old] {
				held := &facts.sites[at]
				if held.role != recordLabel {
					continue
				}

				if found, _ := r.of.answer(one, held); len(found) == 0 {
					r.add(one, held.at, r.name, whyGuess)
				}
			}
		}
	}
}

// refusal is why the new name cannot be taken, or empty.
func (r *renaming) refusal(family []Target) string {
	switch {
	case slices.ContainsFunc(r.edits, r.misnamed):
		return cmp.Or(r.name, `""`) + " is a keyword or not a name"
	case r.clashes(family) || r.clashesInProofs(family):
		return r.name + " is already a name here"
	default:
		return ""
	}
}

// misnamed is true where the file of the edit cannot read the new name as a name.
func (r *renaming) misnamed(edit Rewrite) bool {
	if from := r.of.files[key(edit.File)]; from.parsed().Lang == AnTT {
		read := anttWord(r.name + " ")

		return read.class != word || read.end != len(r.name) ||
			anttKeyword(r.name) && !r.of.facts(from).within(edit.At)
	}

	bare, raw := strings.CutPrefix(r.name, "r#")

	return bare == "_" || !plainName.MatchString(bare) || !raw && keyword(bare)
}

// clashesInProofs is true where a proof that a rename from Rattle reaches already uses the new
// word.
func (r *renaming) clashesInProofs(family []Target) bool {
	return r.of.files[family[0].File].parsed().Lang == Rattle &&
		slices.ContainsFunc(r.edits, r.takenInProof)
}

func (r *renaming) takenInProof(edit Rewrite) bool {
	from := r.of.files[key(edit.File)]
	if from.parsed().Lang != AnTT {
		return false
	}

	facts := r.of.facts(from)

	token := facts.at(edit.At.Start+1) - 1
	if facts.root(token) >= 0 {
		return false
	}

	made := from.text[facts.start(token):edit.At.Start] + r.name +
		from.text[edit.At.End:facts.stop(token)]

	return facts.local(made, edit.At.Start) >= 0 ||
		slices.ContainsFunc(from.parsed().Uses, func(use Use) bool { return use.Name == made }) ||
		slices.ContainsFunc(facts.named[made], func(index int) bool {
			one := facts.sites[index]

			return one.role == declares || one.role == plain && one.bind < 0
		})
}

// clashes is true where the new name would make some word mean something else.
func (r *renaming) clashes(family []Target) bool {
	for index := range family {
		sought := &family[index]
		if r.of.files[sought.File].parsed().Lang == Rattle && r.clash(sought) {
			return true
		}
	}

	return false
}

func (r *renaming) clash(sought *Target) bool {
	switch {
	case sought.Item.Kind == Local || sought.Item.Kind == Param:
		return r.shadows(sought)
	case r.taken(sought):
		return true
	case sought.Item.Container == "":
		return r.bound() || r.captured()
	default:
		return sought.Item.Kind == Func && r.calledOn(sought)
	}
}

// shadows is true where a local under the new name takes a word from another, or loses its own.
func (r *renaming) shadows(sought *Target) bool {
	facts := r.of.facts(r.of.files[sought.File])

	index := slices.IndexFunc(facts.binds, func(one binding) bool {
		return one.at.Start == sought.Item.At.Start
	})

	return index >= 0 && (r.loses(sought.File, facts, &facts.binds[index]) ||
		takes(facts, r.name, &facts.binds[index]))
}

// loses is true where a binding of the new name, further in, would take one of the edits.
func (r *renaming) loses(file string, facts *facts, own *binding) bool {
	return slices.ContainsFunc(r.edits, func(edit Rewrite) bool {
		if edit.File != file || edit.Why == whyString {
			return false
		}

		other := facts.local(r.name, edit.At.Start)

		return other >= 0 && facts.binds[other].at.Start > own.at.Start
	})
}

// takes is true where the binding, under the name, would take a word that means something else.
func takes(facts *facts, name string, own *binding) bool {
	return slices.ContainsFunc(facts.named[name], func(index int) bool {
		one := facts.sites[index]
		if one.at.Start < own.from || one.at.Start >= own.to || one.role != plain ||
			len(one.parts) != 1 {
			return false
		}

		return one.bind < 0 || facts.binds[one.bind].at.Start < own.at.Start
	})
}

// captured is true where the crate already uses the new name for something of the standard
// library.
func (r *renaming) captured() bool {
	return r.spelledSite(func(from *source, one *site) bool {
		if one.role != plain || one.bind >= 0 || len(one.parts) != 1 {
			return false
		}

		found, _ := r.of.answer(from, one)

		return len(found) == 0
	})
}

// calledOn is true where a call of the new name may be on the type of the method.
func (r *renaming) calledOn(method *Target) bool {
	return r.spelledSite(func(from *source, one *site) bool {
		if one.role != member || !one.called {
			return false
		}

		owner := r.of.reader(from).receiver(one.tok - 1)

		return owner == nil || owner.item != nil && owner.item.Item.Name == method.Item.Container
	})
}

// spelledSite is true where a word of the crate that reads as the new name passes.
func (r *renaming) spelledSite(pass func(from *source, one *site) bool) bool {
	for _, edit := range r.edits {
		for _, from := range r.of.found.files[r.of.scope(key(edit.File))] {
			if from.parsed().Lang != Rattle || !strings.Contains(from.text, r.name) {
				continue
			}

			facts := r.of.facts(from)
			if slices.ContainsFunc(facts.named[r.name], func(index int) bool {
				return pass(from, &facts.sites[index])
			}) {
				return true
			}
		}

		break
	}

	return false
}

// fileStays says that a module in a file of its own needs that file renamed too.
func (r *renaming) fileStays(item *Item) {
	if item.Kind == Module && item.Body.Start == item.Body.End {
		r.note("the file of module " + r.old + " keeps its name: rename it too")
	}
}

// bound is true where an item that the rename edits already spells the new name, or its file
// imports it.
func (r *renaming) bound() bool {
	return slices.ContainsFunc(r.edits, r.boundAt)
}

func (r *renaming) boundAt(edit Rewrite) bool {
	from := r.of.files[key(edit.File)]
	if edit.Why == whyString || from.parsed().Lang != Rattle {
		return false
	}

	held := from.parsed().Enclosing(edit.At.Start)
	if held == nil || from.text[max(edit.At.Start-1, 0):edit.At.Start] == "." {
		return false
	}

	facts := r.of.facts(from)
	imported := func(use Use) bool { return use.Name == r.name }

	return slices.ContainsFunc(from.parsed().Uses, imported) ||
		slices.ContainsFunc(facts.named[r.name], func(index int) bool {
			one := facts.sites[index]

			return held.Whole.Start <= one.at.Start && one.at.Start < held.Whole.End &&
				facts.alone(&one)
		})
}

// alone is true of a word that could be taken for a name: not one behind a dot or a path, nor a
// label.
func (f *facts) alone(one *site) bool {
	before := f.is(one.tok - 1)

	return before != "." && before != "::" && one.role != label && one.role != recordLabel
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
		return item.Name == r.name && item.Container == sought.Item.Container &&
			(item.Kind == Field) == (sought.Item.Kind == Field)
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
	out := Renaming{Refused: "", Edits: nil, Notes: nil}

	from := s.files[key(old)]
	if from == nil || from.pkg != "" {
		return out
	}

	s.index()

	moved := followed(from, old, renamed)
	out.Notes = append(out.Notes, moved.notes...)
	next := moved.next

	if !moved.follows {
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
		parent := place{scope: scope, module: now.above}

		files := s.found.modules[parent]
		if len(files) == 0 {
			out.Notes = append(
				out.Notes,
				"no file holds module "+now.above+": nothing is changed, declare mod "+now.name+" there",
			)

			return out
		}

		made.redeclare(holder, &mod.Item, s.files[files[0].path], now.above)
	}

	made.follow(&mod, from.module, next)

	if !sibling && strings.Contains(from.text, kwSuper+"::") {
		made.note(path.Base(renamed) + " has super:: paths: check them after the move")
	}

	return Renaming{Refused: "", Edits: made.edits, Notes: made.notes}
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

// moving is where a moved file lands, and what to say where the mod and use lines cannot follow.
type moving struct {
	next    string
	notes   []string
	follows bool
}

func followed(from *source, old, renamed string) moving {
	next, follows := movedTo(from, renamed)
	same := filepath.Ext(old) == filepath.Ext(renamed)

	if same && (follows || next == from.module) {
		return moving{next: next, notes: nil, follows: follows}
	}

	return moving{next: next, follows: false, notes: []string{
		"mod and use lines do not follow the move of " + filepath.Base(old) + ": check them",
	}}
}

// redeclare moves the mod line, with its doc comment and attributes, into the new parent.
func (r *renaming) redeclare(holder *source, mod *Item, parent *source, above string) {
	whole := Span{Start: documented(holder.text, mod.Whole.Start), End: mod.Whole.End}
	keyword := strings.LastIndex(holder.text[:mod.At.Start], kwMod)
	line := holder.text[whole.Start:keyword]

	if above != "" && !mod.Public {
		line += "pub "
	}

	line += holder.text[keyword:mod.At.Start] + r.name + holder.text[mod.At.End:whole.End]

	newline := "\n"
	if strings.Contains(parent.text, "\r\n") {
		newline = "\r\n"
	}

	head := headEnd(parent.text)
	if head > 0 && parent.text[head-1] != '\n' {
		line = newline + line
	}

	r.edits = append(r.edits,
		Rewrite{File: holder.path, At: ownLines(holder.text, whole), Text: "", Why: ""},
		Rewrite{File: parent.path, At: Span{Start: head, End: head}, Text: line + newline, Why: ""})
}

// documented is the start of the doc comments that stand before an item.
func documented(text string, start int) int {
	all := lex(text)

	index, _ := slices.BinarySearchFunc(all, start, func(one lexeme, at int) int {
		return one.start - at
	})

	for index--; index >= 0 && all[index].class == comment; index-- {
		if outerDoc(text[all[index].start:all[index].end]) {
			start = all[index].start
		}
	}

	return start
}

// ownLines widens a span to its lines where nothing else stands on them.
func ownLines(text string, span Span) Span {
	start := strings.LastIndexByte(text[:span.Start], '\n') + 1
	if strings.TrimSpace(text[start:span.Start]) == "" {
		span.Start = start
	}

	rest, _, found := strings.Cut(text[span.End:], "\n")
	if found && strings.TrimSpace(rest) == "" {
		span.End += len(rest) + 1
	}

	return span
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
