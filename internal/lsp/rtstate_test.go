package lsp_test

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
)

func TestRefreshAsksTheEditorToAskAgain(t *testing.T) {
	t.Parallel()

	var server *lsp.Server

	editor := start(t, func(s *lsp.Server) { server = s })
	editor.initialize(map[string]any{"capabilities": map[string]any{
		"workspace": map[string]any{"codeLens": map[string]any{"refreshSupport": true}},
	}})

	// The editor said nothing about hints, so only the lenses are asked for.
	go server.Refresh("hints", "lenses")

	if got := editor.next()[methodField]; got != "workspace/codeLens/refresh" {
		t.Errorf("asked %v", got)
	}
}

func TestCanOnlyTrustATrustedFolder(t *testing.T) {
	t.Parallel()

	for _, trusted := range []bool{false, true} {
		var server *lsp.Server

		editor := start(t, func(s *lsp.Server) { server = s })
		editor.initialize(map[string]any{
			"initializationOptions": map[string]any{"trusted": trusted},
		})
		// The options are read behind the answer to initialize, and before the next request.
		editor.call("test/unknown", nil)

		if got := server.Can(uriOf(t.TempDir())).Trusted; got != trusted {
			t.Errorf("trusted %v: %v", trusted, got)
		}
	}
}

func TestShapeOutlinesAnAnttFile(t *testing.T) {
	t.Parallel()

	var got []struct {
		Name string `json:"name"`
	}

	session := shapeEditor(t, utf16Name, map[string]string{
		"specs/words.antt": "abbrev pub len : List ℕ → ℕ\nlen [] = 0\nlen (x ∷ rest) = suc (len rest)\n" +
			"\npub zero-len : len [] ≡ 0\nzero-len = refl\n",
	})
	session.of("textDocument/documentSymbol", "specs/words.antt", &got)

	names := make([]string, 0, len(got))
	for _, one := range got {
		names = append(names, one.Name)
	}

	if strings.Join(names, "|") != "len|zero-len" {
		t.Errorf("%q", names)
	}
}
