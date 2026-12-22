package diff_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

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

func TestCompareTenThousandProperties(t *testing.T) {
	t.Parallel()

	props := make([]diff.Property, 10000)
	for idx := range props {
		props[idx] = prop(strconv.Itoa(idx), "proved", "")
	}

	reversed := slices.Clone(props)
	slices.Reverse(reversed)

	start := time.Now()

	if changes := diff.Compare(claims(0, props...), claims(0, reversed...)); len(changes) != 0 {
		t.Fatalf("%d changes", len(changes))
	}

	if took := time.Since(start); took > 500*time.Millisecond {
		t.Errorf("took %s", took)
	}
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

func TestRepeatedOldNameIsComparedOnce(t *testing.T) {
	t.Parallel()

	before := claims(0, slices.Repeat([]diff.Property{prop("safe", "proved", "x")}, 1000)...)
	after := claims(0, prop("safe", "proved", strings.Repeat("y", 1<<16)))

	if changes := diff.Compare(before, after); len(changes) != 1 {
		t.Fatalf("%d changes", len(changes))
	}
}

func TestManyUnprovedModulesCompareQuickly(t *testing.T) {
	t.Parallel()

	modules := make([]string, 200000)
	for idx := range modules {
		modules[idx] = "m" + strconv.Itoa(idx)
	}

	before := &diff.Claims{Properties: nil, UnprovedModules: modules, Axioms: 0, Holes: 0}
	after := &diff.Claims{
		Properties:      nil,
		UnprovedModules: append(slices.Clone(modules), "fresh"),
		Axioms:          0,
		Holes:           0,
	}

	started := time.Now()
	changes := diff.Compare(before, after)

	if len(changes) != 1 || time.Since(started) > 10*time.Second {
		t.Fatalf("%d changes after %s", len(changes), time.Since(started))
	}
}

func TestRenamedPropertyIsNotWeaker(t *testing.T) {
	t.Parallel()

	full := func(name, status string) diff.Property {
		out := prop(name, status, "")
		out.Covers, out.Statement = "json::read", "ensures { true }"

		return out
	}

	before := claims(0, full("read", "proved"))

	text := diff.Format("acme/lib", "1.0.0", "1.0.1",
		diff.Compare(before, claims(0, full("json::read", "proved"))))
	if !strings.Contains(text, "read: renamed to json::read") ||
		!strings.Contains(text, "Nothing is weaker.") || strings.Contains(text, "new property") {
		t.Fatal(text)
	}

	if diff.Weaker(diff.Compare(before, claims(0, full("json::read", "assumed")))) != 1 {
		t.Fatal("a renamed property that is no longer proved is weaker")
	}
}

func TestAddedScopeIsNotWeaker(t *testing.T) {
	t.Parallel()

	before := claims(0, prop("sorted", "proved", ""))
	now := prop("sorted", "proved", "")
	now.Scope, now.Covers = "all inputs", "sort"

	changes := diff.Compare(before, claims(0, now))
	if diff.Weaker(changes) != 0 || len(changes) != 2 {
		t.Fatalf("%+v", changes)
	}
}

func TestOneWeakerChangeIsSingular(t *testing.T) {
	t.Parallel()

	changes := diff.Compare(claims(0), claims(1))
	text := diff.Format("acme/lib", "1.0.0", "1.1.0", changes)

	if !strings.Contains(text, "1 change (!) weakens the contract") {
		t.Error(text)
	}
}
