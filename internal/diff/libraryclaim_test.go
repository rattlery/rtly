package diff_test

import (
	"slices"
	"testing"

	"github.com/rattlery/rtly/internal/diff"
)

const bareSafe = "memory safe, no undefined behaviour"

func safeClaims(pairs ...string) *diff.Claims {
	out := &diff.Claims{} //nolint:exhaustruct_v5 // only the properties count
	for i := 0; i+2 < len(pairs); i += 3 {
		out.Properties = append(
			out.Properties,
			diff.Property{ //nolint:exhaustruct_v5 // a bare claim
				Name: pairs[i], Covers: pairs[i+1], Status: pairs[i+2],
			},
		)
	}

	return out
}

func TestAClaimForEachLibraryKeepsThePackageClaim(t *testing.T) {
	t.Parallel()

	one := safeClaims(bareSafe, "tls", diff.StatusProved)
	each := safeClaims(
		"tls::"+bareSafe, "tls", diff.StatusProved,
		"aes::"+bareSafe, "aes", diff.StatusProved,
	)

	for _, pair := range [][2]*diff.Claims{{one, each}, {each, safeClaims(
		bareSafe, "tls", diff.StatusProved, "aes::"+bareSafe, "aes", diff.StatusProved,
	)}} {
		if changes := diff.Compare(pair[0], pair[1]); diff.Weaker(changes) != 0 {
			t.Errorf("weaker: %v", changes)
		}
	}
}

func TestALibraryThatLostItsClaimIsNamed(t *testing.T) {
	t.Parallel()

	changes := diff.Compare(
		safeClaims(bareSafe, "tls", diff.StatusProved),
		safeClaims("aes::"+bareSafe, "aes", diff.StatusProved),
	)

	want := "tls::" + bareSafe
	if diff.Weaker(changes) != 1 || changes[0].Name != want ||
		changes[0].Text != want+": proved before, now missing" {
		t.Errorf("changes: %v", changes)
	}
}

func TestOnlyALibraryWithoutAClaimIsSaidToHaveNone(t *testing.T) {
	t.Parallel()

	const line = "library tls has no proved claims in this version"

	said := func(changes []diff.Change) bool {
		return slices.ContainsFunc(changes, func(c diff.Change) bool { return c.Text == line })
	}

	before := safeClaims(bareSafe, "tls", diff.StatusProved)

	removed := diff.Compare(before, safeClaims("aes::"+bareSafe, "aes", diff.StatusProved))
	if !said(removed) || diff.Weaker(removed) != 1 {
		t.Errorf("removed: %v", removed)
	}

	assumed := diff.Compare(before, safeClaims(bareSafe, "tls", diff.StatusAssumed))
	if said(assumed) || diff.Weaker(assumed) != 1 {
		t.Errorf("assumed: %v", assumed)
	}
}
