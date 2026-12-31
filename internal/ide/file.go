// Package ide reads Rattle and AnTT source for editors, without the compiler.
package ide

type Lang uint8

const (
	Rattle Lang = iota
	AnTT
)

type Kind uint8

const (
	Func Kind = iota
	Struct
	Enum
	Variant
	Field
	Trait
	Impl
	Module
	Const
	Alias
	Macro
	Spec
	Lemma
	Proof
	Param
	Local
)

type Certainty uint8

const (
	Exact Certainty = iota
	Likely
	Unknown
)

// Span is a range of bytes.
type Span struct{ Start, End int }

type Clause struct {
	Kind, Name, Text string
	At               Span
}

// Enclosing is the innermost item around the offset, or nil.
func (f *File) Enclosing(offset int) *Item {
	var found *Item

	for index := range f.Items {
		item := &f.Items[index]
		if item.Whole.Start <= offset && offset < item.Whole.End &&
			(found == nil || item.Whole.Start >= found.Whole.Start) {
			found = item
		}
	}

	return found
}
