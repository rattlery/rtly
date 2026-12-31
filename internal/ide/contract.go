package ide

import (
	"slices"
	"strings"
)

// Has says whether the item has a clause of one of the kinds, "*" forms included.
func (i *Item) Has(kinds ...string) bool {
	return slices.ContainsFunc(i.Clauses, func(one Clause) bool {
		return slices.Contains(kinds, strings.TrimSuffix(one.Kind, "*"))
	})
}

func (f *File) lexed(span Span) []lexeme {
	text := f.Text[span.Start:span.End]
	read := lex

	if f.Lang == AnTT {
		read = anttLex
	}

	out := slices.DeleteFunc(read(text), func(one lexeme) bool {
		return one.class == comment || one.class == literal
	})
	for index := range out {
		out[index].start += span.Start
		out[index].end += span.Start
	}

	return out
}

func (f *File) find(at Span, match func(string) bool) (Span, bool) {
	for _, one := range f.lexed(at) {
		if match(f.Text[one.start:one.end]) {
			return Span{Start: one.start, End: one.end}, true
		}
	}

	return Span{Start: 0, End: 0}, false
}

// States says whether a function claims anything of itself: a clause about a call, or a mark.
func (f *File) States(item *Item) bool {
	_, marked := f.find(Span{Start: item.Whole.Start, End: item.At.Start}, func(word string) bool {
		return word == "total" || word == "never_panics"
	})

	return marked || item.Has("requires", "ensures", "total_if", "panics_only_if")
}

// Unsafe gives the place of the first unsafe inside the item.
func (f *File) Unsafe(item *Item) (Span, bool) {
	return f.find(item.Whole, func(word string) bool { return word == kwUnsafe })
}

// Axiom says whether an AnTT item is assumed without proof.
func (f *File) Axiom(item *Item) bool {
	if f.Lang != AnTT {
		return false
	}

	_, found := f.find(Span{Start: item.Whole.Start, End: item.At.Start}, func(word string) bool {
		return word == kwAxiom
	})

	return found
}

// OpenProofs are todo! and unimplemented! in Rattle, and the ?holes of AnTT.
func (f *File) OpenProofs() []Span {
	if f.Lang != AnTT {
		return f.Holes
	}

	var out []Span

	for _, one := range f.lexed(Span{Start: 0, End: len(f.Text)}) {
		if f.Text[one.start] == '?' {
			out = append(out, Span{Start: one.start, End: one.end})
		}
	}

	return out
}

// Word is the word of the code at the offset, which comments and strings are not.
func (f *File) Word(offset int) (string, Span) {
	for _, one := range f.lexed(Span{Start: 0, End: len(f.Text)}) {
		if one.class == word && one.start <= offset && offset < one.end {
			return f.Text[one.start:one.end], Span{Start: one.start, End: one.end}
		}
	}

	return "", Span{Start: 0, End: 0}
}

// CallEnd is the end of the arguments of the call whose name ends at the offset, or the offset.
func (f *File) CallEnd(offset int) int {
	depth := 0

	for _, one := range f.lexed(Span{Start: offset, End: len(f.Text)}) {
		switch f.Text[one.start:one.end] {
		case "(":
			depth++
		case ")":
			depth--
			if depth == 0 {
				return one.end
			}
		case ";", "{", "}":
			if depth == 0 {
				return offset
			}
		default:
		}
	}

	return offset
}
