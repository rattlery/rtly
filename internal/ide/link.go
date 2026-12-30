package ide

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"sync"
)

// Snapshot is the project as it was read at one moment.
type Snapshot struct {
	files map[string]*source
	// names holds, for each module name of a locked package, the full name of the package.
	names map[string]string
	found map[string][]Target
	order []string
	once  sync.Once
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

// File is the file as read, or nil when the project has none of this path.
func (s *Snapshot) File(name string) *File {
	one := s.files[key(name)]
	if one == nil {
		return nil
	}

	return one.parsed()
}

// rootOf is the module that a path starts in, for the words that name one.
func rootOf(first, module string) (string, bool) {
	switch first {
	case kwCrate:
		return "", true
	case kwSelf:
		return module, true
	case "super":
		above, _, cut := strings.CutLast(module, "::")
		if !cut {
			above = ""
		}

		return above, true
	default:
		return "", false
	}
}

// mention is a word of a file with the path that leads to it.
type mention struct {
	parts []string
	at    Span
	// called and member: a bracket follows it, or a dot precedes it.
	called, member bool
}

func mentions(text string) []mention {
	all := slices.DeleteFunc(lex(text), func(one lexeme) bool { return one.class == comment })
	spell := func(pos int) string {
		if pos < 0 || pos >= len(all) {
			return ""
		}

		return text[all[pos].start:all[pos].end]
	}

	var out []mention

	for pos, one := range all {
		if one.class != word {
			continue
		}

		start := pos
		for spell(start-1) == "::" && start >= 2 && all[start-2].class == word {
			start -= 2
		}

		made := mention{
			parts: nil, at: Span{Start: one.start, End: one.end},
			called: spell(pos+1) == "(", member: spell(start-1) == ".",
		}
		for spot := start; spot <= pos; spot += 2 {
			made.parts = append(made.parts, strings.TrimPrefix(spell(spot), "r#"))
		}

		out = append(out, made)
	}

	return out
}

// At is what the word at the offset names.
func (s *Snapshot) At(name string, offset int) []Target {
	from := s.files[key(name)]
	if from == nil {
		return nil
	}

	file := from.parsed()
	if found, declares := declared(from, offset); declares {
		return []Target{found}
	}

	for _, use := range file.Uses {
		if use.At.Start <= offset && offset < use.At.End {
			return s.resolve(from, strings.Split(use.Path, "::"), 0)
		}
	}

	for _, one := range mentions(file.Text) {
		if one.at.Start <= offset && offset < one.at.End {
			return s.named(from, &one)
		}
	}

	return nil
}

// declared is the item whose name is at the offset.
func declared(from *source, offset int) (Target, bool) {
	file := from.parsed()
	for index := range file.Items {
		item := &file.Items[index]
		if item.Kind != Impl && item.At.Start <= offset && offset < item.At.End {
			return target(from, item), true
		}
	}

	return Target{}, false //nolint:exhaustruct_v5 // nothing is declared there
}

// Visible is what a plain name can mean in the file: its own top items and what it imports.
func (s *Snapshot) Visible(name string, _ int) []Target {
	from := s.files[key(name)]
	if from == nil {
		return nil
	}

	var out []Target

	file := from.parsed()
	for index := range file.Items {
		if item := &file.Items[index]; item.Container == "" && item.Kind != Impl {
			out = append(out, target(from, item))
		}
	}

	for _, use := range file.Uses {
		out = append(out, s.resolve(from, strings.Split(use.Path, "::"), 0)...)
	}

	return out
}

func (*Snapshot) Members(_ string, _ int) []Target { return nil }

func same(one, other *Target) bool {
	return one.File == other.File && one.Item.At == other.Item.At
}

// References is every place that names the target, its declaration not counted.
//
//nolint:gocritic // callers pass it by value
func (s *Snapshot) References(sought Target) []Ref {
	var out []Ref

	for _, path := range s.paths() {
		from := s.files[path]
		if !strings.Contains(from.text, sought.Item.Name) {
			continue
		}

		file := from.parsed()
		proofs := file.proofSpans()

		for _, one := range mentions(file.Text) {
			if one.parts[len(one.parts)-1] != sought.Item.Name ||
				path == sought.File && one.at.Start == sought.Item.At.Start {
				continue
			}

			for _, found := range s.named(from, &one) {
				if same(&found, &sought) {
					out = append(out, Ref{
						File: path, At: one.at, Sure: found.Sure,
						InContract: within(proofs, one.at.Start), InProof: file.Lang == AnTT,
					})

					break
				}
			}
		}
	}

	return out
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

	for _, one := range mentions(from.text) {
		if !one.called || one.at.Start < sought.Item.Body.Start ||
			one.at.Start >= sought.Item.Body.End {
			continue
		}

		for _, found := range s.named(from, &one) {
			out = append(out, Call{From: sought, To: found, At: one.at})
		}
	}

	return out
}

// Callers is what calls the target.
//
//nolint:gocritic // callers pass it by value
func (s *Snapshot) Callers(sought Target) []Call {
	var out []Call

	for _, ref := range s.References(sought) {
		from := s.files[ref.File]
		rest := strings.TrimSpace(from.text[ref.At.End:])

		item := from.parsed().Enclosing(ref.At.Start)
		if item != nil && strings.HasPrefix(rest, "(") {
			out = append(out, Call{From: target(from, item), To: sought, At: ref.At})
		}
	}

	return out
}

// Symbols finds items by name: the project's first, and names that begin with the query first.
func (s *Snapshot) Symbols(query string, limit int) []Target {
	s.index()

	query = strings.ToLower(query)

	var out []Target

	for _, found := range s.found {
		for index := range found {
			if strings.Contains(strings.ToLower(found[index].Item.Name), query) {
				out = append(out, found[index])
			}
		}
	}

	rank := func(one *Target) int {
		out := 0
		if !one.Local {
			out += 2
		}

		if !strings.HasPrefix(strings.ToLower(one.Item.Name), query) {
			out++
		}

		return out
	}

	slices.SortFunc(out, func(one, other Target) int {
		return cmp.Or(
			cmp.Compare(rank(&one), rank(&other)),
			cmp.Compare(one.Item.Name, other.Item.Name),
			cmp.Compare(one.File, other.File),
			cmp.Compare(one.Item.At.Start, other.Item.At.Start),
		)
	})

	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}

	return out
}

func (s *Snapshot) paths() []string {
	s.index()

	return s.order
}

func (s *Snapshot) index() {
	s.once.Do(func() {
		s.order = slices.Sorted(maps.Keys(s.files))
		s.found = map[string][]Target{}

		for _, name := range s.order {
			one := s.files[name]
			file := one.parsed()

			for index := range file.Items {
				item := &file.Items[index]
				if item.Kind != Impl {
					at := one.pkg + "\x00" + join(one.module, item.Path)
					s.found[at] = append(s.found[at], target(one, item))
				}
			}
		}
	})
}

// resolve finds what a path written in a file names.
func (s *Snapshot) resolve(from *source, parts []string, hops int) []Target {
	s.index()

	if len(parts) == 0 || hops > maxHops {
		return nil
	}

	whole := strings.Join(parts, "::")
	rest := strings.Join(parts[1:], "::")

	if module, rooted := rootOf(parts[0], from.module); rooted {
		return s.lookUp(from.pkg, join(module, rest), hops)
	}

	if found := s.found[from.pkg+"\x00"+join(from.module, whole)]; len(found) > 0 {
		return found
	}

	if found := s.imported(from, parts, hops); len(found) > 0 {
		return found
	}

	if full, known := s.names[parts[0]]; known {
		return s.lookUp(full, rest, hops)
	}

	return s.lookUp(from.pkg, whole, hops)
}

// imported follows the use declarations of a file.
func (s *Snapshot) imported(from *source, parts []string, hops int) []Target {
	for _, use := range from.parsed().Uses {
		path := strings.Split(use.Path, "::")

		var next []string

		switch {
		case use.Name == parts[0] && use.Path != parts[0]:
			next = slices.Concat(path, parts[1:])
		case use.Name == "*":
			next = slices.Concat(path[:len(path)-1], parts)
		default:
			continue
		}

		if found := s.resolve(from, next, hops+1); len(found) > 0 {
			return found
		}
	}

	return nil
}

// lookUp finds an item of a crate by its full path, through what a module passes on.
func (s *Snapshot) lookUp(pkg, full string, hops int) []Target {
	if found := s.found[pkg+"\x00"+full]; len(found) > 0 || full == "" || hops > maxHops {
		return found
	}

	module, name, cut := strings.CutLast(full, "::")
	if !cut {
		module, name = "", full
	}

	return s.passedOn(pkg, module, name, hops)
}

// passedOn follows a use declaration of a module that gives the name on.
func (s *Snapshot) passedOn(pkg, module, name string, hops int) []Target {
	for _, path := range s.order {
		one := s.files[path]
		if one.pkg != pkg || one.module != module {
			continue
		}

		for _, use := range one.parsed().Uses {
			if use.Name == name && use.Path != name {
				return s.resolve(one, strings.Split(use.Path, "::"), hops+1)
			}
		}
	}

	return nil
}

func (s *Snapshot) named(from *source, one *mention) []Target {
	if one.member {
		return nil
	}

	found := s.resolve(from, one.parts, 0)
	if len(found) < 2 { //nolint:mnd // more than one
		return found
	}

	found = slices.Clone(found)
	for index := range found {
		found[index].Sure = Likely
	}

	return found
}
