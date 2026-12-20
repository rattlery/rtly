package diff_test

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/diff"
)

func prop(name, status, says string) diff.Property {
	return diff.Property{
		Name:      name,
		Status:    status,
		Says:      says,
		Scope:     "",
		Covers:    "",
		Statement: "",
	}
}

func claims(holes int, props ...diff.Property) *diff.Claims {
	return &diff.Claims{Properties: props, UnprovedModules: nil, Axioms: 0, Holes: holes}
}

func TestProvedThenMissingAssumedOrHoleIsWeaker(t *testing.T) {
	t.Parallel()

	before := claims(
		0,
		prop("safe", "proved", ""),
		prop("sorted", "proved", ""),
		prop("total", "proved", ""),
	)
	after := claims(2, prop("safe", "assumed", ""), prop("total", "proved", ""))

	changes := diff.Compare(before, after)
	text := diff.Format("acme/lib", "1.0.0", "1.1.0", changes)

	for _, want := range []string{
		"! safe: proved before, now assumed",
		"! sorted: proved before, now missing",
		"! holes: 0 before, now 2",
		"3 changes (!) weaken the contract",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}

	if diff.Weaker(changes) != 3 {
		t.Fatalf("weaker %d", diff.Weaker(changes))
	}
}

func TestChangedContractTextIsFlagged(t *testing.T) {
	t.Parallel()

	before := claims(0, prop("sorted", "proved", "output is sorted and has the same length"))
	after := claims(0, prop("sorted", "proved", "output is sorted"))

	changes := diff.Compare(before, after)
	if diff.Weaker(changes) != 1 || !strings.Contains(changes[0].Text, "says changed") ||
		!strings.Contains(changes[0].Text, "output is sorted and has the same length") {
		t.Fatalf("%+v", changes)
	}
}

func TestStrongerAndNewAreNotWeaker(t *testing.T) {
	t.Parallel()

	before := claims(1, prop("safe", "assumed", ""))
	after := claims(0, prop("safe", "proved", ""), prop("fresh", "proved", ""))

	changes := diff.Compare(before, after)
	text := diff.Format("acme/lib", "1.0.0", "1.1.0", changes)

	if diff.Weaker(changes) != 0 || !strings.Contains(text, "Nothing is weaker.") ||
		!strings.Contains(text, "new property fresh: proved") {
		t.Fatalf("%d\n%s", diff.Weaker(changes), text)
	}
}

func TestNoChanges(t *testing.T) {
	t.Parallel()

	same := claims(0, prop("safe", "proved", "x"))

	text := diff.Format("acme/lib", "1.0.0", "1.0.1", diff.Compare(same, same))
	if !strings.Contains(text, "No contract or claim changes.") {
		t.Fatal(text)
	}
}

func TestNewUnprovedModuleAndAxiomsAreWeaker(t *testing.T) {
	t.Parallel()

	before := claims(0)
	after := &diff.Claims{Properties: nil, UnprovedModules: []string{"io"}, Axioms: 3, Holes: 0}

	if got := diff.Weaker(diff.Compare(before, after)); got != 2 {
		t.Fatalf("weaker %d", got)
	}
}
