package diff_test

import (
	"testing"

	"github.com/rattlery/rtly/internal/diff"
)

func TestALibraryThatLosesItsProofsIsNamed(t *testing.T) {
	t.Parallel()

	before := &diff.Claims{Properties: nil, UnprovedModules: nil, Axioms: 0, Holes: 0}
	after := &diff.Claims{
		Properties:      nil,
		UnprovedModules: []string{"learning::*"},
		Axioms:          0,
		Holes:           0,
	}

	got := diff.Compare(before, after)
	if len(got) != 1 || got[0].Text != "library learning is no longer proved" || !got[0].Weaker {
		t.Errorf("%+v", got)
	}
}
