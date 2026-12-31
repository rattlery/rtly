package ide

import (
	"slices"
	"strings"
	"testing"
)

func TestAnttReadingKeepsWhatBindsAndWhatOnlyModifies(t *testing.T) {
	t.Parallel()

	const text = "pub data D\n    : Nat → Type 0 where\n  mk : (n : Nat)\n      (a : Nat)\n      → D n\n\n" +
		"f a = a\n\nmodule _ where\n  g {y} x =\n    y\n\n  instance abbrev pub i : Nat\n\n" +
		"private\ndef c : Nat\n\nunfoldable pub axiom h : Nat\n"

	file := Read("a.antt", text)
	facts := analyse(file, readOutline(file))

	var bound []string

	words := make([]string, 0, len(facts.sites))

	for i := range facts.sites {
		one := &facts.sites[i]
		words = append(words, one.name())

		if one.bind >= 0 {
			line, _, _ := strings.Cut(text[one.at.Start:], "\n")
			bound = append(bound, line)
		}
	}

	for _, want := range []string{"a = a", "y} x =", "y"} {
		if !slices.Contains(bound, want) {
			t.Errorf("%q binds nothing, bound are %q", want, bound)
		}
	}

	if slices.Contains(words, "private") || slices.Contains(words, "instance") {
		t.Errorf("a modifier is no use of a name: %q", words)
	}

	last := &file.Items[len(file.Items)-1]
	if last.Name != "h" || !last.Public || len(file.Axioms()) != 1 {
		t.Errorf("got %q public=%v axioms=%v", last.Name, last.Public, file.Axioms())
	}
}
