package ide

import "slices"

type bindingMode uint8

const (
	byValue bindingMode = iota
	byShared
	byExclusive
)

// take is the type of the name at the lexeme target, which the pattern from pos to end binds in
// a value of the type held.
func (u *unitOf) take(pos, end int, held *shape, mode bindingMode, target int) *shape {
	pos, end = u.alternative(pos, end, target)
	if held == nil || pos >= end || u.typing.depth > maxTypes {
		return nil
	}

	u.typing.depth++
	defer func() { u.typing.depth-- }()

	switch u.is(pos) {
	case "&":
		next := pos + 1
		if u.is(next) == kwMut {
			next++
		}

		if held.form != formRef || mode != byValue {
			return nil
		}

		return u.take(next, end, held.elem(), byValue, target)
	case kwRef, kwMut:
		return u.marked(pos, held, mode, target)
	}

	if pos == target {
		return bindAs(held, mode)
	}

	return u.destructure(pos, end, held, mode, target)
}

// alternative is the part of an or-pattern that holds the target.
//
//nolint:gocritic,revive // the start and the end of a part
func (u *unitOf) alternative(pos, end, target int) (int, int) {
	for pos < end {
		next := u.find(pos, end, "|")
		if target >= pos && target < next {
			return pos, next
		}

		pos = next + 1
	}

	return pos, end
}

// marked is the type of a name behind ref or mut.
func (u *unitOf) marked(pos int, held *shape, mode bindingMode, target int) *shape {
	shared := u.is(pos) == kwRef
	exclusive := shared && u.is(pos+1) == kwMut

	if exclusive {
		pos++
	}

	switch {
	case pos+1 != target:
		return nil
	case shared:
		return wrapped(exclusive, held)
	case mode == byValue:
		return held
	default:
		// Editions differ on what mut does to a binding by reference.
		return nil
	}
}

func bindAs(held *shape, mode bindingMode) *shape {
	switch mode {
	case byShared:
		return wrapped(false, held)
	case byExclusive:
		return wrapped(true, held)
	case byValue:
		return held
	default:
		return nil
	}
}

// destructure takes a value apart. A pattern that looks through a reference binds by reference.
func (u *unitOf) destructure(pos, end int, held *shape, mode bindingMode, target int) *shape {
	held, mode = through(held, mode)
	if held == nil {
		return nil
	}

	switch {
	case u.is(pos) == "(" && held.form == formTuple:
		return u.positional(pos, held.args, mode, target)
	case u.is(pos) == "[" && (held.form == formSlice || held.form == formArray):
		return u.sliced(pos, held.elem(), mode, target)
	case u.is(pos+1) == "@":
		return u.take(pos+2, end, held, mode, target) //nolint:mnd // behind the name and the sign
	default:
		return u.constructor(pos, held, mode, target)
	}
}

// constructor takes apart what a path names with fields behind it.
func (u *unitOf) constructor(pos int, held *shape, mode bindingMode, target int) *shape {
	last := pos
	for u.is(last+1) == "::" && u.isWord(last+2) { //nolint:mnd // the sign and the word
		last += 2
	}

	switch u.is(last + 1) {
	case "(":
		return u.positional(last+1, u.payload(u.is(last), held), mode, target)
	case "{":
		return u.byName(last+1, u.is(last), held, mode, target)
	default:
		return nil
	}
}

// through looks behind the references of a value, which sets how its parts are bound.
func through(held *shape, mode bindingMode) (*shape, bindingMode) {
	for held != nil && held.form == formRef {
		switch {
		case !held.mut:
			mode = byShared
		case mode == byValue:
			mode = byExclusive
		default:
		}

		held = held.elem()
	}

	return held, mode
}

// parts is the places where each part of the bracket group at open begins and ends.
func (u *unitOf) partsOf(open int) []Span {
	closed := min(u.pair[open], len(u.all))

	var out []Span

	for pos := open + 1; pos < closed; {
		next := u.find(pos, closed, ",")
		out = append(out, Span{Start: pos, End: next})
		pos = next + 1
	}

	return out
}

func (u *unitOf) positional(open int, types []*shape, mode bindingMode, target int) *shape {
	parts := u.partsOf(open)
	rest := slices.IndexFunc(parts, u.isRest)

	if rest < 0 && len(parts) != len(types) || len(parts) > len(types)+1 {
		return nil
	}

	index := slices.IndexFunc(
		parts,
		func(part Span) bool { return target >= part.Start && target < part.End },
	)
	if index < 0 {
		return nil
	}

	part := parts[index]
	if rest >= 0 && index > rest {
		index += len(types) - len(parts)
	}

	if index < 0 || index >= len(types) {
		return nil
	}

	return u.take(part.Start, part.End, types[index], mode, target)
}

// isRest is true of the two dots that stand for the parts that a pattern leaves out.
func (u *unitOf) isRest(part Span) bool {
	return part.End == part.Start+len("..") && u.is(part.Start) == "." && u.is(part.Start+1) == "."
}

func (u *unitOf) sliced(open int, elem *shape, mode bindingMode, target int) *shape {
	for _, part := range u.partsOf(open) {
		// A name for the rest has the type of a slice or an array, which is left unsaid.
		if target >= part.Start && target < part.End &&
			u.find(part.Start, part.End, "@") == part.End {
			return u.take(part.Start, part.End, elem, mode, target)
		}
	}

	return nil
}

// variant is the fields of the struct or the variant that a pattern names.
func (u *unitOf) variant(name string, held *shape) *fields {
	if held.item == nil {
		return nil
	}

	if held.item.Item.Kind == Struct {
		if name != held.name && name != selfType {
			return nil
		}

		return u.typing.fieldsOf(held.item)
	}

	found := u.typing.of.membersNamed(held.item, name)
	if len(found) != 1 || found[0].Item.Kind != Variant {
		return nil
	}

	return u.typing.fieldsOf(&found[0])
}

// payload is the types inside a tuple variant or a tuple struct.
func (u *unitOf) payload(name string, held *shape) []*shape {
	if index, ok := wrapperPart(name, held); ok {
		return []*shape{held.args[index]}
	}

	holds := u.variant(name, held)
	if holds == nil {
		return nil
	}

	out := make([]*shape, len(holds.listed))
	for at, one := range holds.listed {
		out[at] = replaced(one, given(holds.generics, held.args), set(holds.generics))
	}

	return out
}

// wrapperPart is the place in Option or Result of what Some, Ok or Err holds.
func wrapperPart(name string, held *shape) (int, bool) {
	option := held.foreign(typeOption) && len(held.args) == 1
	result := held.foreign(typeResult) && len(held.args) == 2 //nolint:mnd // a value and an error

	switch {
	case name == kwSome && option, name == nameOk && result:
		return 0, true
	case name == nameErr && result:
		return 1, true
	default:
		return 0, false
	}
}

func (u *unitOf) byName(open int, name string, held *shape, mode bindingMode, target int) *shape {
	holds := u.variant(name, held)
	if holds == nil {
		return nil
	}

	for _, part := range u.partsOf(open) {
		if target < part.Start || target >= part.End {
			continue
		}

		field := part.Start
		for u.is(field) == kwRef || u.is(field) == kwMut {
			field++
		}

		declared := replaced(
			holds.named[u.is(field)],
			given(holds.generics, held.args),
			set(holds.generics),
		)
		if u.is(field+1) == ":" {
			field += len(": ")

			return u.take(field, part.End, declared, mode, target)
		}

		return u.take(part.Start, part.End, declared, mode, target)
	}

	return nil
}
