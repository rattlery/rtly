package constraint_test

import (
	"testing"

	"github.com/rattlery/rtly/internal/constraint"
)

const caretRange = "^1.2"

func TestMatch(t *testing.T) {
	t.Parallel()

	for _, row := range []struct {
		rng, version string
		want         bool
	}{
		{caretRange, "1.9.0", true},
		{caretRange, "1.1.9", false},
		{caretRange, "2.0.0", false},
		{"^0.2.3", "0.2.9", true},
		{"^0.2.3", "0.3.0", false},
		{"^0.0.3", "0.0.4", false},
		{"~1.2.3", "1.2.9", true},
		{"~1.2.3", "1.3.0", false},
		{"~1", "1.9.0", true},
		{">=1.0,<2", "1.5.0", true},
		{">=1.0,<2", "2.0.0", false},
		{"=1.2", "1.2.7", true},
		{"=1.2.0", "1.2.1", false},
		{"^1.0", "1.5.0-rc.1", false},
		{"^1.0.0-rc.1", "1.0.0-rc.2", true},
		{"banana", "1.0.0", false},
	} {
		if got := constraint.Match(row.rng, row.version); got != row.want {
			t.Errorf("%s %s: %v", row.rng, row.version, got)
		}
	}
}
