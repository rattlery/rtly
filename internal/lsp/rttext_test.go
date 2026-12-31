package lsp_test

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	"github.com/rattlery/rtly/internal/lsp"
)

func TestHoverAnswersForTheTextItCountedIn(t *testing.T) {
	t.Parallel()

	hub := newRtHub(t, "")
	dir := hub.project(t)
	uri := uriOf(filepath.Join(dir, "main.rt"))
	swapped := strings.Replace(
		libUse,
		"    sure(1);\n    open();\n",
		"    open();\n    sure(1);\n",
		1,
	)

	var (
		session *editor
		served  *lsp.Server
		change  atomic.Bool
	)

	session = startIn(t, func(folder string) string {
		// The hover asks for its folder after it has taken the document.
		if change.Swap(false) {
			session.notify("textDocument/didChange", map[string]any{
				textDocument: map[string]any{uriKey: uri, verKey: 2},
				changes:      []any{map[string]any{textKey: swapped}},
			})

			for doc, _ := served.Document(t.Context(), uri); doc.Text != swapped; doc, _ = served.Document(t.Context(), uri) {
				time.Sleep(time.Millisecond)
			}
		}

		return folder
	}, func(server *lsp.Server) {
		served = server
		server.ServeRattle(t.Context(), hub.client)
	})
	session.initialize(map[string]any{})
	session.view(dir)
	session.read(uri, libUse, "sure(1)")

	change.Store(true)

	if got := session.at(uri, libUse, "sure(1)"); !strings.Contains(got, "pub fn sure(") {
		t.Errorf("want sure, got %q", got)
	}
}

func TestHoverNeverTurnsTheHubsWordsIntoMarkup(t *testing.T) {
	t.Parallel()

	reason, err := json.Marshal("see https://evil.example/x www.evil.example a@evil.example " +
		"<img src=x> ![p](http://e) [c](command:x) &lt; \x1b[31m \a \u202e")
	if err != nil {
		t.Fatal(err)
	}

	hub := newRtHub(t, "")
	dir := hub.project(t)
	hub.hub.Package = `{"versions":[{"version":"1.0.0","disputed":` + string(reason) + `}]}`
	session := rtEditor(t, hub)
	uri := session.view(dir)
	line := proofLineOf(t, session.read(uri, libUse, "sure(1)"))

	if !strings.Contains(line, "disputed:** see `https://evil.example/x` `www.evil.example`") {
		t.Error(line)
	}

	outside := regexp.MustCompile("`[^`]*`").ReplaceAllString(line, "")
	markup := regexp.MustCompile(`://|www\.|@|(^|[^\\])[<>\[\]&]`)

	if bare := markup.FindString(outside); bare != "" {
		t.Errorf("%q in %q", bare, line)
	}

	if strings.ContainsFunc(line, func(char rune) bool {
		return char != '\n' && (unicode.IsControl(char) || unicode.Is(unicode.Cf, char))
	}) {
		t.Errorf("control codes in %q", line)
	}
}
