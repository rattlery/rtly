package ide

import (
	"slices"
	"strings"
	"unicode/utf8"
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

// anttEnds are the characters that no AnTT name holds, with « » left out for the word itself:
// «axiom» is a name.
const anttEnds = " \t\r\n\f(){}⦃⦄.;,@\""

// Axioms are the names that an AnTT file assumes without proof, in any block. The compiler
// reserves the word, so wherever it stands alone it declares one.
func (f *File) Axioms() []Span {
	if f.Lang != AnTT {
		return nil
	}

	var out []Span

	all := anttWords(f.Text).all
	for pos, one := range all {
		if f.Text[one.start:one.end] != kwAxiom || !f.alone(one.start, one.end) {
			continue
		}

		next := pos + 1
		for next < len(all) && slices.Contains([]string{kwPub, "«"}, f.Text[all[next].start:all[next].end]) {
			next++
		}

		if next < len(all) {
			start := all[next].start
			size := strings.IndexAny(f.Text[start:], anttEnds+"»")

			if size < 0 {
				size = len(f.Text) - start
			}

			out = append(out, Span{Start: start, End: start + size})
		}
	}

	return out
}

func (f *File) alone(start, end int) bool {
	before, _ := utf8.DecodeLastRuneInString(f.Text[:start])
	after, _ := utf8.DecodeRuneInString(f.Text[end:])

	return (start == 0 || strings.ContainsRune(anttEnds, before)) &&
		(end == len(f.Text) || strings.ContainsRune(anttEnds, after))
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
