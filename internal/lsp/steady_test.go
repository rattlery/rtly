package lsp_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
)

func TestAPanicEndsOneAnswerNotTheServer(t *testing.T) {
	t.Parallel()

	edit := start(t, func(server *lsp.Server) {
		server.Requests["test/panic"] = func(context.Context, json.RawMessage) (any, error) {
			panic("boom")
		}
		server.Register(lsp.Feature{ //nolint:exhaustruct_v5 // only what panics
			Langs: []string{lsp.LanguageRattle}, Job: lsp.Look,
			Changed: func(context.Context, lsp.Place) { panic("bang") },
		})
		server.ServeFeatures()
	})
	edit.initialize(map[string]any{})

	uri := uriOf(filepath.Join(t.TempDir(), "broken.rt"))
	edit.notify("textDocument/didOpen", open(uri, "fn a() {}"))

	if got := edit.until("window/logMessage"); !strings.Contains(got, "bang") {
		t.Error("the panic is not logged:", got)
	}

	id := edit.ask("test/panic", nil)

	for {
		got := edit.next()
		if got["id"] != float64(id) {
			continue
		}

		if got["error"] == nil {
			t.Error("a panic answered:", got)
		}

		break
	}

	edit.answer(hoverMethod, map[string]any{
		textDocument: map[string]any{uriKey: uri},
		position:     map[string]any{lineKey: 0, charKey: 3},
	})
}

func TestTypingIsReadOnceItPauses(t *testing.T) {
	t.Parallel()

	var reads atomic.Int32

	edit := start(t, func(server *lsp.Server) {
		server.Register(lsp.Feature{ //nolint:exhaustruct_v5 // only what is counted
			Langs: []string{lsp.LanguageRattle}, Job: lsp.Look,
			Changed: func(_ context.Context, at lsp.Place) {
				reads.Add(1)
				server.Notify("test/read", at.Doc.Text)
			},
		})
		server.ServeFeatures()
	})
	edit.initialize(map[string]any{})

	uri := uriOf(filepath.Join(t.TempDir(), "typed.rt"))
	edit.notify("textDocument/didOpen", open(uri, ""))
	edit.until("test/read")

	for version := 2; version <= 40; version++ {
		edit.notify("textDocument/didChange", map[string]any{
			textDocument: map[string]any{uriKey: uri, verKey: version},
			changes:      []any{map[string]any{textField: strings.Repeat("x", version)}},
		})
	}

	if got := edit.until("test/read"); !strings.Contains(got, strings.Repeat("x", 40)) {
		t.Error("read before the last edit:", got)
	}

	if got := reads.Load(); got != 2 {
		t.Error("readings:", got)
	}
}
