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

// Unfinished is every place of an AnTT file that marks a proof as not written: a ?hole, a {! !}
// hole, and the words sorry and admit.
func (f *File) Unfinished() []Span {
	if f.Lang != AnTT {
		return nil
	}

	var out []Span

	all := f.lexed(Span{Start: 0, End: len(f.Text)})
	braced := false

	for pos, one := range all {
		word, next := f.Text[one.start:one.end], f.joined(all, pos)

		if braced {
			braced = !strings.HasSuffix(word, "!") || next != "}"

			continue
		}

		braced = word == "{" && next == "!"

		switch {
		case braced:
			out = append(out, Span{Start: one.start, End: all[pos+1].end})
		case word == "?" || f.admits(word, one):
			out = append(out, Span{Start: one.start, End: one.end})
		default:
		}
	}

	return out
}

// joined is the lexeme that follows without a space, or empty.
func (f *File) joined(all []lexeme, pos int) string {
	if pos+1 == len(all) || all[pos+1].start != all[pos].end {
		return ""
	}

	return f.Text[all[pos+1].start:all[pos+1].end]
}

func (f *File) admits(word string, one lexeme) bool {
	return (word == "sorry" || word == "admit") && f.alone(one.start, one.end) &&
		!f.declares(one.start)
}

// Literals are the strings, characters and numbers of a Rattle text, as written.
func Literals(text string) []string {
	var out []string

	for _, one := range lex(text) {
		if one.class == literal {
			out = append(out, strings.ReplaceAll(text[one.start:one.end], "\r\n", "\n"))
		}
	}

	return out
}

// declares is true of a name that starts a line or names a declaration.
func (f *File) declares(at int) bool {
	return at == 0 || f.Text[at-1] == '\n' ||
		slices.ContainsFunc(f.Items, func(item Item) bool { return item.At.Start == at })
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
