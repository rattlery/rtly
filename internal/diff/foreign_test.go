package diff_test

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/diff"
)

func TestNewlySayingForeignCodeIsNewsAndNothingWeaker(t *testing.T) {
	t.Parallel()

	claims := func(scope string) *diff.Claims {
		return &diff.Claims{
			Properties: []diff.Property{
				{
					Name:      "safe",
					Status:    diff.StatusProved,
					Says:      "",
					Scope:     scope,
					Covers:    "",
					Statement: "",
				},
			},
			UnprovedModules: nil, Axioms: 0, Holes: 0,
		}
	}

	for _, was := range []string{"", "rests on github.com/a/b 0.1.0"} {
		now := strings.TrimPrefix(was+"; assumes foreign code", "; ")

		got := diff.Compare(claims(was), claims(now))
		if len(got) != 1 || got[0].Text != "safe: now says it assumes foreign code" ||
			got[0].Weaker {
			t.Errorf("%q: %+v", was, got)
		}
	}
}
