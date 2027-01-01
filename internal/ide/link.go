package ide

import (
	"cmp"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// Snapshot is the project as it was read at one moment.
type Snapshot struct {
	files map[string]*source
	// names holds, for each module name of a locked package, the full name of the package.
	names map[string]string
	found *tables
	order []string
	once  sync.Once
}

type tables struct {
	// modules and files are the files of each module and of each scope, in path order.
	modules map[place][]*source
	files   map[string][]*source
	scopes  map[string]string
	// crates holds the crate folders of the project by their name.
	crates map[string]string
	// members, traits and impls are by the declaration of the type or trait.
	members map[declaration][]group
	traits  map[declaration][]declaration
	impls   map[declaration][]Target
	// read holds the facts of the files already asked for.
	read, listed sync.Map
	linked       sync.Once
}

type place struct{ scope, module string }

type declaration struct {
	file string
	at   int
}

// group is the members that one block of one file holds.
type group struct {
	from  *source
	items []int
}

// maxHops ends use declarations that lead back to each other.
const maxHops = 8

func join(prefix, name string) string {
	switch {
	case prefix == "":
		return name
	case name == "":
		return prefix
	default:
		return prefix + "::" + name
	}
}

func target(one *source, item *Item) Target {
	return Target{
		File: one.path, Package: one.pkg, Version: one.version, Item: *item,
		Local: one.pkg == "", Sure: Exact,
	}
}

func bound(one *source, facts *facts, index int) Target {
	local := &facts.binds[index]

	return target(one, &Item{
		Kind: local.kind, Name: local.name, Path: local.name, Container: "", Signature: local.name,
		Doc: "", Clauses: nil, At: local.at, Body: Span{Start: 0, End: 0},
		Whole: Span{Start: local.at.Start, End: local.to}, Hash: [32]byte{},
		Public: false, Ghost: false, Test: false,
	})
}

// crateOf is the folder of the crate that a file belongs to, by its path.
func crateOf(name string) string {
	name = filepath.ToSlash(name)
	for dir := path.Dir(name); dir != "." && dir != path.Dir(dir); dir = path.Dir(dir) {
		if base := path.Base(dir); base == "src" || base == "specs" || base == "proofs" {
			return path.Dir(dir)
		}
	}

	return path.Dir(name)
}

// scopeOf is what two files share when a path of one can reach the other.
func scopeOf(one *source) string {
	if one.pkg != "" {
		return one.pkg + "\x00"
	}

	return "\x00" + crateOf(one.path)
}

// File is the file as read, or nil when the project has none of this path.
func (s *Snapshot) File(name string) *File {
	one := s.files[key(name)]
	if one == nil {
		return nil
	}

	return one.parsed()
}

// Prepare reads ahead what the answers need.
func (s *Snapshot) Prepare() {
	s.link()
	spread(len(s.order), func(index int) { s.files[s.order[index]].facts() })
}

// traitName is the last name of the trait that an impl is for.
func traitName(code *facts, item *Item) (string, bool) {
	pos := code.at(item.Whole.Start)
	end := code.at(item.Body.Start)

	for pos < end && code.is(pos) != kwImpl {
		pos++
	}

	pos++
	if code.is(pos) == "<" {
		pos = code.findTyped(pos+1, end, ">") + 1
	}

	middle := code.findTyped(pos, end, kwFor, kwWhere)
	if code.is(middle) != kwFor {
		return "", false
	}

	name := -1

	for next := pos; next < middle && code.is(next) != "<"; next++ {
		if code.isWord(next) {
			name = next
		}
	}

	return code.is(name), name >= 0
}

// rootOf is the module that a path starts in, for the words that name one.
func rootOf(first, module string) (string, bool) {
	switch first {
	case kwCrate:
		return "", true
	case kwSelf:
		return module, true
	case kwSuper:
		above, _, cut := strings.CutLast(module, "::")
		if !cut {
			above = ""
		}

		return above, true
	default:
		return "", false
	}
}

// supers climbs for each leading "super" but the last, which rootOf reads.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func supers(module string, parts []string) (string, []string) {
	for len(parts) > 1 && parts[0] == kwSuper {
		module, _ = rootOf(kwSuper, module)
		if parts[1] != kwSuper {
			return module, append([]string{kwSelf}, parts[1:]...)
		}

		parts = parts[1:]
	}

	return module, parts
}

func unsure(found []Target, sure Certainty) []Target {
	if len(found) == 0 {
		return nil
	}

	if len(found) > 1 {
		sure = Unknown
	}

	found = slices.Clone(found)
	for index := range found {
		found[index].Sure = sure
	}

	return found
}

func same(one, other *Target) bool {
	return one.File == other.File && one.Item.At == other.Item.At
}

// References is every place that names the target, its declaration not counted.
//
//nolint:gocritic // callers pass it by value
func (s *Snapshot) References(sought Target) []Ref {
	var out []Ref

	local := sought.Item.Kind == Local || sought.Item.Kind == Param

	for _, name := range s.paths() {
		from := s.files[name]
		if local && name != sought.File && from.parsed().Lang == Rattle ||
			!strings.Contains(from.text, sought.Item.Name) {
			continue
		}

		out = append(out, s.refsIn(from, &sought)...)
	}

	return out
}

func (f *facts) inContract(offset int) bool {
	item := f.file.Enclosing(offset)
	if item == nil {
		return false
	}

	for _, clause := range item.Clauses {
		if clause.At.Start <= offset && offset < clause.At.End {
			return true
		}
	}

	for _, use := range f.file.Uses {
		if use.InContract && use.At.Start == offset {
			return true
		}
	}

	return false
}

type verdict struct {
	sure  Certainty
	names bool
}

// standsAlone is true of a plain name that only its module decides.
func (f *facts) standsAlone(one *site) bool {
	return one.role == plain && one.bind < 0 && one.owner == nil && len(one.parts) == 1 &&
		f.file.Lang == Rattle && !f.inMacro(one.at.Start)
}

// Calls is what the target's own code calls.
//
//nolint:gocritic // callers pass it by value
func (s *Snapshot) Calls(sought Target) []Call {
	from := s.files[sought.File]
	if from == nil {
		return nil
	}

	var out []Call

	facts := s.facts(from)

	for index := range facts.sites {
		one := &facts.sites[index]
		if one.at.Start < sought.Item.Body.Start || one.at.Start >= sought.Item.Body.End ||
			!one.called && facts.file.Lang == Rattle || one.role == declares {
			continue
		}

		found, _ := s.answer(from, one)
		for at := range found {
			if calls(found[at].Item.Kind) {
				out = append(out, Call{From: sought, To: found[at], At: one.at})
			}
		}
	}

	return out
}

func calls(kind Kind) bool {
	return kind == Func || kind == Spec || kind == Lemma || kind == Proof || kind == Macro
}

// Callers is what calls the target.
//
//nolint:gocritic // callers pass it by value
func (s *Snapshot) Callers(sought Target) []Call {
	refs := s.References(sought)
	out := make([]Call, 0, len(refs))

	var last enclosing

	for _, ref := range refs {
		from := s.files[ref.File]
		facts := s.facts(from)

		one := facts.site(ref.At.Start)
		if one == nil || !one.called && facts.file.Lang == Rattle {
			continue
		}

		item := last.at(from, facts.file, ref.At.Start)
		if item != nil && calls(item.Kind) &&
			(item.Kind != Proof || item.Name != sought.Item.Name) {
			out = append(out, Call{From: target(from, item), To: sought, At: ref.At})
		}
	}

	return out
}

// enclosing remembers the last item found: the refs of one function come together, and looking
// for it anew costs most.
type enclosing struct {
	from *source
	item *Item
}

func (e *enclosing) at(from *source, file *File, offset int) *Item {
	if from != e.from || e.item == nil || e.item.Kind != Func ||
		offset < e.item.Body.Start || offset >= e.item.Body.End {
		e.from, e.item = from, file.Enclosing(offset)
	}

	return e.item
}

// Symbols finds items by name: the project's first, and names that begin with the query first.
func (s *Snapshot) Symbols(query string, limit int) []Target {
	s.index()

	query = strings.ToLower(query)

	type match struct {
		from        *source
		name        string
		rank, index int
	}

	var matches []match

	for _, name := range s.order {
		one := s.files[name]
		facts := s.outline(one)

		for index, lower := range facts.lower {
			if lower == "" || !strings.Contains(lower, query) {
				continue
			}

			rank := 0
			if one.pkg != "" {
				rank += 2
			}

			if !strings.HasPrefix(lower, query) {
				rank++
			}

			matches = append(matches, match{
				from: one, name: one.parsed().Items[index].Name, rank: rank, index: index,
			})
		}
	}

	slices.SortFunc(matches, func(one, other match) int {
		return cmp.Or(
			cmp.Compare(one.rank, other.rank), cmp.Compare(one.name, other.name),
			cmp.Compare(one.from.path, other.from.path), cmp.Compare(one.index, other.index),
		)
	})

	if limit > 0 && len(matches) > limit {
		matches = matches[:limit]
	}

	out := make([]Target, 0, len(matches))
	for _, found := range matches {
		out = append(out, target(found.from, &found.from.parsed().Items[found.index]))
	}

	return out
}

// Axioms are those of every AnTT file read, in any block.
func (s *Snapshot) Axioms() []Target {
	s.index()

	var out []Target

	for _, name := range s.order {
		one := s.files[name]
		file := one.parsed()

		for _, at := range file.Axioms() {
			var item Item

			item.Name, item.At, item.Whole = file.Text[at.Start:at.End], at, at
			out = append(out, target(one, &item))
		}
	}

	return out
}

func (s *Snapshot) index() {
	s.once.Do(func() {
		s.order = slices.Sorted(maps.Keys(s.files))
		s.found = &tables{
			modules: map[place][]*source{},
			files:   map[string][]*source{},
			scopes:  map[string]string{},
			crates:  map[string]string{},
			members: map[declaration][]group{},
			traits:  map[declaration][]declaration{},
			impls:   map[declaration][]Target{},
			read:    sync.Map{},
			listed:  sync.Map{},
			linked:  sync.Once{},
		}

		for _, name := range s.order {
			one := s.files[name]
			scope := scopeOf(one)
			s.found.scopes[name] = scope
			s.found.files[scope] = append(s.found.files[scope], one)
			at := place{scope: scope, module: one.module}
			s.found.modules[at] = append(s.found.modules[at], one)

			if one.pkg == "" {
				s.found.crates[strings.ReplaceAll(path.Base(crateOf(one.path)), "-", "_")] = scope
			}
		}
	})
}

// facts is the facts of a file, looked up once for each snapshot.
func (s *Snapshot) facts(one *source) *facts {
	s.index()

	if held, ok := s.found.read.Load(one); ok {
		made, _ := held.(*facts) //nolint:errcheck,revive // only facts are stored

		return made
	}

	made := one.facts()
	s.found.read.Store(one, made)

	return made
}

// outline is the declarations of a file, looked up once for each snapshot.
func (s *Snapshot) outline(one *source) *outline {
	if held, ok := s.found.listed.Load(one); ok {
		made, _ := held.(*outline) //nolint:errcheck,revive // only outlines are stored

		return made
	}

	made := one.outline()
	s.found.listed.Store(one, made)

	return made
}

// items are the declarations of a crate or package with the full path.
func (s *Snapshot) items(scope, full string) []Target {
	s.index()

	var out []Target

	for module, rest := "", full; rest != ""; {
		for _, one := range s.found.modules[place{scope: scope, module: module}] {
			for _, index := range s.outline(one).paths[rest] {
				out = append(out, target(one, &one.parsed().Items[index]))
			}
		}

		head, tail, cut := strings.Cut(rest, "::")
		if !cut {
			break
		}

		module, rest = join(module, head), tail
	}

	return out
}

// link files every block of members under its type.
func (s *Snapshot) link() {
	s.index()
	s.found.linked.Do(func() {
		spread(len(s.order), func(index int) {
			if one := s.files[s.order[index]]; one.parsed().Lang == Rattle {
				s.facts(one)
			}
		})

		for _, name := range s.order {
			one := s.files[name]
			if one.parsed().Lang == Rattle {
				s.linkFile(one)
			}
		}
	})
}

func (s *Snapshot) linkFile(one *source) {
	reader := s.reader(one)
	file := one.parsed()

	for _, held := range reader.facts.holdings {
		holder := &file.Items[held.holder]
		if owner, ok := s.ownerOf(reader, holder); ok {
			s.found.members[owner] = append(s.found.members[owner],
				group{from: one, items: held.items})
		}
	}

	for _, index := range reader.facts.impls {
		s.implementation(reader, &file.Items[index])
	}
}

// ownerOf is the declaration that the members of an item belong to.
func (s *Snapshot) ownerOf(reader *reader, holder *Item) (declaration, bool) {
	if holder.Kind != Impl {
		return declaration{file: reader.from.path, at: holder.At.Start}, true
	}

	return s.typeNamed(reader, holder.Whole.Start, []string{holder.Name})
}

func (s *Snapshot) typeNamed(reader *reader, offset int, parts []string) (declaration, bool) {
	found := s.resolveIn(reader.from, reader.module(offset), parts, 0)
	for index := range found {
		if kind := found[index].Item.Kind; kind == Struct || kind == Enum || kind == Trait {
			return declaration{file: found[index].File, at: found[index].Item.At.Start}, true
		}
	}

	return declaration{file: "", at: 0}, false
}

// implementation reads "impl Trait for Type".
func (s *Snapshot) implementation(reader *reader, item *Item) {
	name, found := traitName(reader.facts, item)
	if !found {
		return
	}

	trait, known := s.typeNamed(reader, item.Whole.Start, []string{name})
	if !known {
		return
	}

	s.found.impls[trait] = append(s.found.impls[trait], target(reader.from, item))

	if made, typed := s.typeNamed(reader, item.Whole.Start, []string{item.Name}); typed {
		s.found.traits[made] = append(s.found.traits[made], trait)
	}
}

// membersWith is the members of a type that pass, with what its traits have a body for.
func (s *Snapshot) membersWith(owner *Target, pass func(name string) bool) []Target {
	s.link()

	var out []Target

	have := map[string]bool{}
	gather := func(at declaration) {
		taken := len(out)

		for _, group := range s.found.members[at] {
			items := group.from.parsed().Items
			for _, index := range group.items {
				if name := items[index].Name; pass(name) && !have[name] {
					out = append(out, target(group.from, &items[index]))
				}
			}
		}

		for index := taken; index < len(out); index++ {
			have[out[index].Item.Name] = true
		}
	}

	own := declaration{file: owner.File, at: owner.Item.At.Start}
	gather(own)

	for _, trait := range s.found.traits[own] {
		gather(trait)
	}

	return out
}

func (s *Snapshot) membersOf(of *Target) []Target {
	return s.membersWith(of, func(string) bool { return true })
}

func (s *Snapshot) membersNamed(of *Target, name string) []Target {
	return s.membersWith(of, func(found string) bool { return found == name })
}

func (s *Snapshot) scope(name string) string { return s.found.scopes[name] }

// sharing is the declarations of the name that stand in the crate of the file.
func (s *Snapshot) sharing(file, name string) []Target {
	var out []Target

	for _, one := range s.found.files[s.scope(file)] {
		for _, index := range s.outline(one).names[name] {
			out = append(out, target(one, &one.parsed().Items[index]))
		}
	}

	return out
}

// resolve finds what a path written in a file names.
func (s *Snapshot) resolve(from *source, parts []string, hops int) []Target {
	return s.resolveIn(from, from.module, parts, hops)
}

// resolveIn is resolve for a path written in an inline module of the file.
func (s *Snapshot) resolveIn(from *source, module string, parts []string, hops int) []Target {
	s.index()

	if len(parts) == 0 || hops > maxHops {
		return nil
	}

	module, parts = supers(module, parts)

	scope := s.scope(from.path)
	asker := place{scope: scope, module: module}
	whole := strings.Join(parts, "::")
	rest := strings.Join(parts[1:], "::")

	if base, rooted := rootOf(parts[0], module); rooted {
		return s.lookUp(asker, scope, join(base, rest), hops)
	}

	if found := s.items(scope, join(module, whole)); len(found) > 0 {
		return found
	}

	if found := s.imported(from, module, parts, hops); len(found) > 0 {
		return found
	}

	if full, known := s.names[parts[0]]; known {
		return s.lookUp(asker, full+"\x00", rest, hops)
	}

	found := s.lookUp(asker, scope, whole, hops)
	if len(found) > 0 || len(parts) == 1 || from.pkg != "" {
		return found
	}

	return s.sibling(asker, parts[0], rest, hops)
}

// sibling finds a path that starts with the name of another crate of the project.
func (s *Snapshot) sibling(asker place, head, rest string, hops int) []Target {
	if head == "std" || head == "core" || head == "alloc" {
		return nil
	}

	if scope, known := s.found.crates[head]; known {
		return s.lookUp(asker, scope, rest, hops)
	}

	var out []Target

	for _, name := range slices.Sorted(maps.Keys(s.found.crates)) {
		out = append(out, s.items(s.found.crates[name], rest)...)
	}

	return unsure(out, Likely)
}

// imported follows the use declarations of a file: a named one, else its globs.
func (s *Snapshot) imported(from *source, module string, parts []string, hops int) []Target {
	var globs []Use

	for _, use := range from.parsed().Uses {
		switch {
		case use.Name == parts[0] && use.Path != parts[0]:
			next := slices.Concat(strings.Split(use.Path, "::"), parts[1:])
			if found := s.resolveIn(from, module, next, hops+1); len(found) > 0 {
				return found
			}
		case use.Name == "*":
			globs = append(globs, use)
		default:
		}
	}

	return s.globUsed(from, module, globs, parts, hops)
}

// lookUp finds an item of a crate by its full path, through what a module passes on.
func (s *Snapshot) lookUp(asker place, scope, full string, hops int) []Target {
	if found := s.items(scope, full); len(found) > 0 || full == "" || hops > maxHops {
		return found
	}

	module, name, cut := strings.CutLast(full, "::")
	if !cut {
		module, name = "", full
	}

	return s.passedOn(asker, scope, module, name, hops)
}

// passedOn follows a use declaration of a module that gives the name on.
func (s *Snapshot) passedOn(asker place, scope, module, name string, hops int) []Target {
	spot := place{scope: scope, module: module}
	for _, one := range s.found.modules[spot] {
		for _, use := range one.parsed().Uses {
			if use.Name != name || use.Path == name || use.InContract || inline(one, use.At.Start) {
				continue
			}

			if !visible(use.Vis, spot, asker) {
				return nil
			}

			return s.resolve(one, strings.Split(use.Path, "::"), hops+1)
		}
	}

	return s.globbed(asker, scope, module, name)
}

// namesTarget says whether the word names the target, and how sure that is.
func (s *Snapshot) namesTarget(from *source, one *site, sought *Target) verdict {
	found, _ := s.answer(from, one)
	if one.owner != nil && one.role == plain {
		found = append(slices.Clip(found), s.labelled(from, one)...)
	}

	for index := range found {
		if same(&found[index], sought) || s.proves(&found[index], sought) {
			return verdict{sure: found[index].Sure, names: true}
		}
	}

	return verdict{sure: Unknown, names: false}
}

// refsIn is the places of one file that name the target.
func (s *Snapshot) refsIn(from *source, sought *Target) []Ref {
	var out []Ref

	facts := s.facts(from)
	// A name alone means the same everywhere in one module.
	alone := map[string]verdict{}
	reader := s.reader(from)

	for _, index := range facts.named[sought.Item.Name] {
		one := &facts.sites[index]
		if from.path == sought.File && one.at.Start == sought.Item.At.Start {
			continue
		}

		var got verdict

		if facts.standsAlone(one) {
			module := reader.module(one.at.Start)

			held, known := alone[module]
			if !known {
				held = s.namesTarget(from, one, sought)
				alone[module] = held
			}

			got = held
		} else {
			got = s.namesTarget(from, one, sought)
		}

		if got.names {
			out = append(out, Ref{
				File: from.path, At: one.at, Sure: got.sure,
				InContract: facts.inContract(one.at.Start), InProof: facts.file.Lang == AnTT,
			})
		}
	}

	return out
}

// proves is true for the proof that has to carry the name of the function.
func (s *Snapshot) proves(found, function *Target) bool {
	if found.Item.Kind != Proof || function.Item.Kind != Func || function.Item.Test ||
		found.Item.Name != function.Item.Name {
		return false
	}

	functions := s.namesakes(found, Func)

	return len(functions) == 1 && same(&functions[0], function)
}

func (s *Snapshot) paths() []string {
	s.index()

	return s.order
}
