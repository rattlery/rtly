package goals_test

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/goals"
)

const proof = "double : ℕ → ℕ\ndouble zero = zero\ndouble (suc n) =\n  suc ?h\n\nabbrev pub zz : ℕ\n"

func TestClauseIsTheEquationAroundALine(t *testing.T) {
	t.Parallel()

	for line, want := range map[int][2]int{0: {0, 1}, 2: {2, 5}, 3: {2, 5}, 4: {0, 0}, 9: {0, 0}} {
		first, last := goals.Clause(proof, line)
		if first != want[0] || last != want[1] {
			t.Errorf("line %d: %d to %d, want %v", line, first, last, want)
		}
	}
}

func TestNameAtAndWhetherItIsDeclared(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"double", "zz"} {
		at := strings.LastIndex(proof, name) + 1
		if found := goals.NameAt(proof, at); found != name || !goals.Defines(proof, found) {
			t.Errorf("%s: %q", name, found)
		}
	}

	for _, name := range []string{"suc", "pub", "abbrev", "", "-x"} {
		if goals.Defines(proof, name) {
			t.Errorf("%q is not declared", name)
		}
	}
}
