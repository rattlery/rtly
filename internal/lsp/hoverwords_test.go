package lsp_test

import (
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
)

func TestHoverTextsExactly(t *testing.T) {
	t.Parallel()

	for name, state := range lsp.HoverStates() {
		if state.Got != state.Want {
			t.Errorf("%s:\n got %q\nwant %q", name, state.Got, state.Want)
		}
	}
}
