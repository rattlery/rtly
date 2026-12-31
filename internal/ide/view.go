package ide

import (
	"maps"
	"slices"
	"strings"
)

// Visible is what a plain name can mean at the offset: locals, the file's items and imports.
func (s *Snapshot) Visible(name string, offset int) []Target {
	from := s.files[key(name)]
	if from == nil {
		return nil
	}

	var out []Target

	facts := s.facts(from)
	reader := s.reader(from)

	for _, word := range slices.Sorted(maps.Keys(facts.bound)) {
		if index := facts.local(word, offset); index >= 0 {
			out = append(out, bound(from, facts, index))
		}
	}

	module := reader.module(offset)

	file := from.parsed()
	for index := range file.Items {
		item := &file.Items[index]
		if item.Kind != Impl && (item.Container == "" ||
			join(from.module, item.Path) == join(module, item.Name)) {
			out = append(out, target(from, item))
		}
	}

	for _, use := range file.Uses {
		parts := strings.Split(use.Path, "::")
		if use.Name != "*" {
			out = append(out, s.resolveIn(from, module, parts, 0)...)

			continue
		}

		out = append(out, s.below(from, module, parts[:len(parts)-1])...)
	}

	return out
}

// below is every item that "use path::*" brings in.
func (s *Snapshot) below(from *source, module string, parts []string) []Target {
	s.index()

	scope := s.scope(from.path)

	var base string

	if rooted, ok := rootOf(parts[0], module); ok {
		base = join(rooted, strings.Join(parts[1:], "::"))
	} else if full, known := s.names[parts[0]]; known {
		scope, base = full+"\x00", strings.Join(parts[1:], "::")
	} else {
		base = strings.Join(parts, "::")
	}

	direct := map[string][]Target{}

	for _, one := range s.found.files[scope] {
		items := one.parsed().Items

		for path, found := range s.outline(one).paths {
			rest, under := join(one.module, path), true
			if base != "" {
				rest, under = strings.CutPrefix(rest, base+"::")
			}

			if !under || strings.Contains(rest, "::") {
				continue
			}

			for _, index := range found {
				direct[rest] = append(direct[rest], target(one, &items[index]))
			}
		}
	}

	var out []Target

	for _, name := range slices.Sorted(maps.Keys(direct)) {
		out = append(out, direct[name]...)
	}

	return out
}

// Members is what can stand behind the dot or the "::" that ends before the offset.
func (s *Snapshot) Members(name string, offset int) []Target {
	from := s.files[key(name)]
	if from == nil {
		return nil
	}

	owner := s.reader(from).before(offset)
	if owner == nil || owner.item == nil {
		return nil
	}

	return slices.Clone(s.membersOf(owner.item))
}

// before is the type that the dot or the "::" before the offset looks into.
func (r *reader) before(offset int) *typ {
	words := r.facts
	pos := words.at(offset)

	for pos > 0 && words.isWord(pos-1) && words.stop(pos-1) >= offset {
		pos--
	}

	sign := pos - 1

	switch words.is(sign) {
	case ".":
		return r.receiver(sign)
	case "::":
		parts := []string{words.is(sign - 1)}
		for next := sign - len("x::"); words.is(next+1) == "::" && words.isWord(next); next -= len("::") {
			parts = slices.Insert(parts, 0, words.is(next))
		}

		return r.named(parts, offset, nil)
	default:
		return nil
	}
}

// TypeOf is the declaration of the type of what the word at the offset names.
func (s *Snapshot) TypeOf(name string, offset int) []Target {
	var out []Target

	found := s.At(name, offset)
	for index := range found {
		owner := s.typeOfTarget(&found[index])
		for owner != nil && owner.item == nil && len(owner.args) > 0 {
			owner = owner.args[0]
		}

		if owner != nil && owner.item != nil {
			out = append(out, *owner.item)
		}
	}

	return out
}

func (s *Snapshot) typeOfTarget(found *Target) *typ {
	there := s.files[found.File]
	reader := s.reader(there)

	if reader.facts.file.Lang == AnTT {
		return nil
	}

	kind := found.Item.Kind

	switch {
	case kind == Local || kind == Param:
		return reader.bindingOf(found)
	case kind == Field || kind == Const:
		return s.reader(there).declaredType(found, ",", "}", "=", ";")
	case kind == Func:
		return reader.returned(found, nil)
	case kind == Variant:
		return s.holder(there, found)
	case holdsMembers(kind):
		return &typ{item: found, name: found.Item.Name, args: nil}
	default:
	}

	return nil
}

// holder is the type of a variant: its enum.
func (s *Snapshot) holder(there *source, variant *Target) *typ {
	holders := s.resolve(there, []string{variant.Item.Container}, 0)
	if len(holders) == 0 {
		return nil
	}

	return &typ{item: &holders[0], name: holders[0].Item.Name, args: nil}
}

// bindingOf is the type of the local or parameter that the target declares.
func (r *reader) bindingOf(found *Target) *typ {
	words := r.facts
	if index := words.local(found.Item.Name, found.Item.Whole.End-1); index >= 0 {
		return r.binding(index)
	}

	for _, index := range words.bound[found.Item.Name] {
		if words.binds[index].at == found.Item.At {
			return r.binding(index)
		}
	}

	return nil
}

// Implementations is the other side of a declaration: the impls of a trait, the methods for a
// trait method, and the specs and proofs of a function or the other way round.
//
//nolint:gocritic // callers pass it by value
func (s *Snapshot) Implementations(sought Target) []Target {
	s.link()

	kind := sought.Item.Kind
	if kind == Trait {
		return slices.Clone(s.found.impls[declaration{file: sought.File, at: sought.Item.At.Start}])
	}

	if kind == Spec || kind == Lemma || kind == Proof {
		return s.namesakes(&sought, Func)
	}

	if kind != Func {
		return nil
	}

	if found := s.methodsFor(&sought); len(found) > 0 {
		return found
	}

	return append(s.namesakes(&sought, Spec), s.namesakes(&sought, Proof)...)
}

// methodsFor is each body that an impl gives for a method of a trait.
func (s *Snapshot) methodsFor(method *Target) []Target {
	var out []Target

	for trait, impls := range s.found.impls {
		if trait.file != method.File || !s.holdsAt(trait, method.Item.Container) {
			continue
		}

		for index := range impls {
			out = append(out, s.bodies(&impls[index], method.Item.Name)...)
		}
	}

	return out
}

func (s *Snapshot) holdsAt(sought declaration, name string) bool {
	return slices.ContainsFunc(s.files[sought.file].parsed().Items, func(item Item) bool {
		return item.At.Start == sought.at && item.Name == name
	})
}

// bodies is each method of the name inside one impl.
func (s *Snapshot) bodies(impl *Target, name string) []Target {
	var out []Target

	one := s.files[impl.File]
	file := one.parsed()
	whole := impl.Item.Whole

	for index := range file.Items {
		item := &file.Items[index]
		if item.Name == name && item.Kind == Func &&
			whole.Start <= item.Whole.Start && item.Whole.End <= whole.End {
			out = append(out, target(one, item))
		}
	}

	return out
}

// namesakes is the items of one kind that share the name, in the same crate.
func (s *Snapshot) namesakes(sought *Target, kind Kind) []Target {
	return ofKind(s.sharing(sought.File, sought.Item.Name), kind)
}
