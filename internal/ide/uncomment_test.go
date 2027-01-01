package ide_test

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/ide"
)

func TestUncommentedKeepsWhatFollowsAComment(t *testing.T) {
	t.Parallel()

	for _, one := range [][2]string{
		{"result > x // and never\n && result < 10", "result > x && result < 10"},
		{"a /* one /* two */ three */ b", "a b"},
		{"if x >= 0 { x } else {-x} && result >= 0", "if x >= 0 { x } else {-x} && result >= 0"},
		{"x - --1 > 0 && x < 10", "x - --1 > 0 && x < 10"},
		{"--x > 0 && x < 10", "--x > 0 && x < 10"},
		{"match o { None => {-1} Some(v) => {v} } >= 0", "match o { None => {-1} Some(v) => {v} } >= 0"},
		{`s == "// no -- comment" && t`, `s == "// no -- comment" && t`},
		{"a // all that is left", "a"},
		{"a - b", "a - b"},
	} {
		if got := strings.Join(strings.Fields(ide.Uncommented(one[0])), " "); got != one[1] {
			t.Errorf("%q: want %q, got %q", one[0], one[1], got)
		}
	}
}

func TestAnTTTextLosesItsOwnComments(t *testing.T) {
	t.Parallel()

	const text = "a -- rest\nb {- c -} d // e"
	for name, want := range map[string]string{"specs/Lib.antt": "a b d // e", "lib.rt": "a -- rest b {- c -} d"} {
		if got := strings.Join(strings.Fields(ide.DetailIn(name, text)), " "); got != want {
			t.Errorf("%s: want %q, got %q", name, want, got)
		}
	}
}
