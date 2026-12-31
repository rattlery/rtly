package lsp_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lsp"
)

const absSource = "pub fn abs(x: i64) -> i64\nensures low { result <= x }\n" +
	"ensures high { result >= 0 }\n{ x }\n"

// ownLibrary is a package folder whose published version states what the folder does.
//
//nolint:gocritic // nonamedreturns forbids the names
func ownLibrary(t *testing.T) (*fetchtest.Hub, string) {
	t.Helper()

	manifest := `{"name":"github.com/acme/lib","version":"1.0.0"}`
	hub := fetchtest.New(t, "acme", "lib", map[string][]byte{
		libVersion: fetchtest.TarFiles(t, "", manifest, map[string]string{libName: absSource}),
	})
	dir := t.TempDir()
	lib := filepath.Join(dir, "src", "lib.rt")

	err := os.MkdirAll(filepath.Dir(lib), 0o750)
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, "rattlery.json"), []byte(manifest), 0o600)
	}

	if err == nil {
		err = os.WriteFile(lib, []byte(absSource), 0o600)
	}

	if err != nil {
		t.Fatal(err)
	}

	return hub, lib
}

func TestPromiseLensAfterComparing(t *testing.T) {
	t.Parallel()

	hub, lib := ownLibrary(t)
	session := start(t, func(server *lsp.Server) {
		cache := t.TempDir()
		server.ServeRattle(t.Context(), func(string) (*fetch.Client, error) {
			client := hub.Client()
			client.CacheDir = cache

			return client, nil
		})
		server.ServeFeatures()
	})
	session.initialize(map[string]any{})

	uri := "file:///" + strings.TrimPrefix(filepath.ToSlash(lib), "/")
	session.notify("textDocument/didOpen", map[string]any{
		textDocument: map[string]any{
			uriKey: uri, "languageId": "rattle", verKey: 1,
			"text": strings.Replace(absSource, "ensures low { result <= x }\n", "", 1),
		},
	})

	where := map[string]any{textDocument: map[string]any{uriKey: uri}}
	first := session.answer("textDocument/codeLens", where)

	if !strings.Contains(first, "Compare with my last version") {
		t.Fatal(first)
	}

	folder, err := json.Marshal(map[string]string{"folder": uri})
	if err != nil {
		t.Fatal(err)
	}

	session.answer("workspace/executeCommand", map[string]any{
		commandField: "rattlery.server.comparePromises",
		"arguments":  []any{json.RawMessage(folder)},
	})

	got := session.answer("textDocument/codeLens", where)
	if !strings.Contains(got, "Drops a promise of 1.0.0: abs.low") {
		t.Error(got)
	}

	page := session.answer("rattlery/view", map[string]any{"id": "promises", uriKey: uri})
	for _, want := range []string{"1.1.0 would fit", "no longer stated", "Would be claims"} {
		if !strings.Contains(page, want) {
			t.Error(want, "is not in", page)
		}
	}
}
