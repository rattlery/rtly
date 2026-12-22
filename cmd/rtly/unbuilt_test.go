package main

import (
	"maps"
	"testing"

	"github.com/rattlery/core/claims"
)

func TestOnlyTheBuiltLibraryIsChecked(t *testing.T) {
	t.Parallel()

	claimed := []claims.Property{
		{Name: "a", Status: "proved", Says: "", Scope: "", Covers: "holdout::f", Statement: ""},
		{Name: "b", Status: "assumed", Says: "", Scope: "", Covers: "learning", Statement: ""},
		{Name: "c", Status: "proved", Says: "", Scope: "", Covers: "", Statement: ""},
	}

	if got := unbuilt(claimed, "holdout"); !maps.Equal(got, map[string]bool{"b": true}) {
		t.Errorf("skipped %v", got)
	}

	if got := unbuilt(claimed, ""); len(got) != 0 {
		t.Errorf("skipped without a library %v", got)
	}
}

func TestInfoNamesAWholeUnprovedLibrary(t *testing.T) {
	t.Parallel()

	got := unprovedText([]string{"ml::*", "core::sort"})
	if got != "ml (whole library), core::sort" {
		t.Fatalf("unproved text: %q", got)
	}
}
