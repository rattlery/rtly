package gaps

import "math/big"

type kind uint8

const (
	// kindAny is the not yet known inside of a None.
	kindAny kind = iota
	// kindNumber is an integer of a not yet known width.
	kindNumber
	kindInt
	kindBool
	kindUnit
	kindNever
	kindTuple
	kindOption
	kindSlice
)

const (
	maxNest  = 3
	maxWidth = 8
	wordBits = 64
)

type typ struct {
	bound  *typ
	elems  []*typ
	bits   int
	kind   kind
	signed bool
	// ref marks a parameter that the code takes by reference.
	ref bool
}

func plain(of kind) *typ {
	return &typ{bound: nil, elems: nil, bits: 0, kind: of, signed: false, ref: false}
}

func intType(bits int, signed bool) *typ {
	out := plain(kindInt)
	out.bits, out.signed = bits, signed

	return out
}

func compound(of kind, elems ...*typ) *typ {
	out := plain(of)
	out.elems = elems
	need(len(elems) <= maxWidth && out.nest() <= maxNest)

	return out
}

type numberType struct {
	name   string
	bits   int
	signed bool
}

// numberTypes lists a longer name before a shorter one that ends it.
//
//nolint:mnd // each width is the one its name says
func numberTypes() []numberType {
	return []numberType{
		{name: "usize", bits: wordBits, signed: false},
		{name: "isize", bits: wordBits, signed: true},
		{name: "u16", bits: 16, signed: false},
		{name: "u32", bits: 32, signed: false},
		{name: "u64", bits: wordBits, signed: false},
		{name: "i16", bits: 16, signed: true},
		{name: "i32", bits: 32, signed: true},
		{name: "i64", bits: wordBits, signed: true},
		{name: "u8", bits: 8, signed: false},
		{name: "i8", bits: 8, signed: true},
	}
}

func named(name string) (*typ, bool) {
	if name == "bool" {
		return plain(kindBool), true
	}

	for _, one := range numberTypes() {
		if one.name == name {
			return intType(one.bits, one.signed), true
		}
	}

	return nil, false
}

func (t *typ) final() *typ {
	for t.bound != nil {
		t = t.bound
	}

	return t
}

func (t *typ) nest() int {
	t = t.final()
	deepest := 0

	for _, one := range t.elems {
		deepest = max(deepest, one.nest()+1)
	}

	return deepest
}

func (t *typ) integer() bool {
	of := t.final().kind

	return of == kindInt || of == kindNumber
}

// settled says that no part of the type is still open.
func (t *typ) settled() bool {
	t = t.final()
	for _, one := range t.elems {
		if !one.settled() {
			return false
		}
	}

	return t.kind != kindAny && t.kind != kindNumber
}

// unify makes two types one and gives it.
func unify(first, second *typ) *typ {
	first, second = first.final(), second.final()

	switch {
	case first == second || second.kind == kindNever:
		return first
	case first.kind == kindNever:
		return second
	case first.kind == kindAny:
		return bind(first, second)
	case second.kind == kindAny:
		return bind(second, first)
	default:
		return settle(first, second)
	}
}

// settle gives a number of open width the width of the other.
func settle(first, second *typ) *typ {
	switch {
	case first.kind == kindNumber && second.integer():
		first.bound = second

		return second
	case second.kind == kindNumber && first.integer():
		second.bound = first

		return first
	default:
		return same(first, second)
	}
}

// bind fills the inside of a None, with nothing that could hold itself.
func bind(open, with *typ) *typ {
	need(
		with.kind != kindOption && with.kind != kindSlice &&
			(with.kind != kindTuple || with.settled()),
	)
	open.bound = with

	return with
}

func same(first, second *typ) *typ {
	need(first.kind == second.kind && first.bits == second.bits && first.signed == second.signed)
	need(len(first.elems) == len(second.elems))

	for index := range first.elems {
		unify(first.elems[index], second.elems[index])
	}

	return first
}

// width gives the bounds of an integer type. An integer of no stated width is an i32.
func (t *typ) width() (*big.Int, *big.Int) { //nolint:gocritic,revive // nonamedreturns forbids the names
	t = t.final()
	bits, signed := t.bits, t.signed

	if t.kind == kindNumber {
		bits, signed = 32, true
	}

	one := big.NewInt(1)

	if signed {
		high := new(big.Int).Lsh(one, uint(bits-1))

		return new(big.Int).Neg(high), new(big.Int).Sub(high, one)
	}

	high := new(big.Int).Lsh(one, uint(bits))

	return new(big.Int), high.Sub(high, one)
}

func (t *typ) holds(n *big.Int) bool {
	low, high := t.width()

	return n.Cmp(low) >= 0 && n.Cmp(high) <= 0
}

func (t *typ) bitsNow() (int, bool) {
	t = t.final()
	if t.kind == kindNumber {
		return 32, true //nolint:mnd // Rust's integer where nothing says one
	}

	return t.bits, t.signed
}
