package gaps_test

import (
	"slices"
	"testing"

	"github.com/rattlery/rtly/internal/gaps"
	"github.com/rattlery/rtly/internal/ide"
)

func TestParamsAreAsWrittenAndThereWithNothingFound(t *testing.T) {
	t.Parallel()

	file := ide.Read("lib.rt", "pub fn pick(x: u64, mut all: &[u8], two: (u8,  bool),"+
		" three: Option</*[a](command:x)*/\n// b\n u64>) -> u64\n"+
		"    ensures { result ≡ x }\n{ x }\n")

	found := gaps.NewFinder().Source(file).Find(t.Context(), &file.Items[0])
	if found == nil || len(found.Gaps) != 0 {
		t.Fatal(found)
	}

	want := []gaps.Param{
		{Name: "x", Type: "u64"},
		{Name: "all", Type: "&[u8]"},
		{Name: "two", Type: "(u8, bool)"},
		{Name: "three", Type: "Option<u64>"},
	}
	if got := gaps.Params(file, &file.Items[0]); !slices.Equal(got, want) {
		t.Error(got)
	}
}
