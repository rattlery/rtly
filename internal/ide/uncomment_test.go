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
		{"a -- rest\nb {- c -} d", "a b d"},
		{`s == "// no -- comment" && t`, `s == "// no -- comment" && t`},
		{"a // all that is left", "a"},
		{"a - b", "a - b"},
	} {
		if got := strings.Join(strings.Fields(ide.Uncommented(one[0])), " "); got != one[1] {
			t.Errorf("%q: want %q, got %q", one[0], one[1], got)
		}
	}
}
