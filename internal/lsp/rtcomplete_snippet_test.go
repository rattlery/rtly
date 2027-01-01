package lsp_test

import (
	"slices"
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
)

func TestAnEditorWithOwnSnippetsIsNotGivenThemTwice(t *testing.T) {
	t.Parallel()

	for _, own := range []bool{false, true} {
		editor := &typing{
			editor: start(t, (*lsp.Server).ServeFeatures),
			texts:  map[string]string{}, versions: map[string]int{}, dir: t.TempDir(),
		}
		editor.initialize(map[string]any{
			rootKey: uriOf(editor.dir), "initializationOptions": map[string]any{"ownSnippets": own},
		})

		got := labels(editor.items("src/lib.rt", cursor))

		if slices.Contains(got, "impl Model") == own ||
			slices.Contains(got, "fn with contract") == own {
			t.Errorf("own %v: want the repeated snippets only without, got %q", own, got)
		}

		if !slices.Contains(got, "#[total]") {
			t.Errorf("own %v: want the snippet no editor has, got %q", own, got)
		}
	}
}
