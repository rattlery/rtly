package lsp

import (
	"strings"
	"testing"
)

//nolint:exhaustruct_v5 // bare items
func TestAnItemWithNoProofStateHasNoBrackets(t *testing.T) {
	t.Parallel()

	for want, item := range map[string]pageItem{
		"### DecodeError":   {Name: "DecodeError"},
		"### turn (proved)": {Name: "turn", Status: "proved"},
	} {
		if got := item.lines()[0]; got != want || strings.Contains(got, "()") {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
