package pack_test

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/pack"
)

func TestFitCutsAtASentenceOrAWord(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("word ", 60)

	for text, want := range map[string]string{
		"Short.":                 "Short.",
		"Short one. " + long:     "Short one.",
		long:                     strings.Repeat("word ", 38) + "word...",
		strings.Repeat("a", 300): strings.Repeat("a", 197) + "...",
	} {
		got, _ := pack.Fit(text)
		if got != want || len(got) > pack.MaxDescription {
			t.Errorf("%q: %q", text, got)
		}
	}
}
