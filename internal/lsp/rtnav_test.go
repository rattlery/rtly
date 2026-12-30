package lsp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
)

const navSource = `struct Cup {
    size: u32,
}

struct Box {
    size: u32,
}

fn fill(cup: Cup) -> u32 {
    cup.size + more(cup.size)
}

fn more(by: u32) -> u32 {
    by
}

fn pick() -> u32 {
    mystery().size
}
`

// navCursor is the position behind the text before "|" of the marker.
func navCursor(t *testing.T, marker string) lsp.Position {
	t.Helper()

	before, after, _ := strings.Cut(marker, "|")

	start := strings.Index(navSource, before+after)
	if start < 0 {
		t.Fatalf("no %q", before+after)
	}

	upTo := navSource[:start+len(before)]

	return lsp.Position{
		Line: strings.Count(upTo, "\n"), Character: len(upTo) - strings.LastIndex(upTo, "\n") - 1,
	}
}

type asking struct {
	TextDocument map[string]any `json:"textDocument"`
	Context      map[string]any `json:"context"`
	Position     lsp.Position   `json:"position"`
}

type shortPlace struct {
	Certainty string    `json:"certainty"`
	Range     lsp.Range `json:"range"`
}

// brief is a result in short: each location as line:character, with what is not certain.
func brief(t *testing.T, result any) []string {
	t.Helper()

	body, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}

	var places []shortPlace

	err = json.Unmarshal(body, &places)
	if err != nil {
		t.Fatalf("%s: %v", body, err)
	}

	out := make([]string, 0, len(places))

	for _, one := range places {
		short := fmt.Sprintf(
			"%d:%d %s",
			one.Range.Start.Line,
			one.Range.Start.Character,
			one.Certainty,
		)
		out = append(out, strings.TrimSpace(short))
	}

	return out
}

type naming struct {
	t       *testing.T
	session *editor
	hover   func(context.Context, string, string, int) string
	dir     string
	uri     string
}

// nameProject opens a project of one file whose text on disk differs from the editor's.
func nameProject(t *testing.T) *naming {
	t.Helper()

	dir := t.TempDir()
	path := filepath.Join(dir, "src", "lib.rt")
	files := map[string]string{filepath.Join(dir, "rtly.toml"): "", path: "fn old() {}\n"}

	err := os.MkdirAll(filepath.Dir(path), 0o700)
	if err != nil {
		t.Fatal(err)
	}

	for name, text := range files {
		err = os.WriteFile(name, []byte(text), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	made := &naming{t: t, session: nil, hover: nil, dir: dir, uri: uriOf(path)}
	made.session = start(t, func(server *lsp.Server) { made.hover = lsp.ForNames(server) })

	offered, ok := made.session.initialize(map[string]any{})["capabilities"].(map[string]any)
	if !ok || offered["referencesProvider"] == nil || offered["workspaceSymbolProvider"] == nil {
		t.Fatalf("offered %v", offered)
	}

	made.session.notify("textDocument/didOpen", open(made.uri, navSource))

	return made
}

func (e *naming) request(method string, params any) any {
	e.t.Helper()

	answer, code := e.session.call(method, params)
	if code != 0 {
		e.t.Fatalf("%s: %v", method, answer)
	}

	return answer["result"]
}

func (e *naming) at(position lsp.Position) asking {
	return asking{
		TextDocument: map[string]any{uriKey: e.uri},
		Context:      map[string]any{"includeDeclaration": true},
		Position:     position,
	}
}

func (e *naming) ask(method, marker string) any {
	e.t.Helper()

	return e.request(method, e.at(navCursor(e.t, marker)))
}

func (e *naming) wants(method, marker string, want ...string) {
	e.t.Helper()

	if got := brief(e.t, e.ask(method, marker)); !slices.Equal(got, want) {
		e.t.Errorf("%s at %s gives %q, not %q", method, marker, got, want)
	}
}

func (e *naming) wantsCallsAndSymbols() {
	e.t.Helper()

	items, ok := e.ask("textDocument/prepareCallHierarchy", "fn mo|re").([]any)
	if !ok || len(items) != 1 {
		e.t.Fatalf("items %v", items)
	}

	for method, want := range map[string]string{
		"callHierarchy/incomingCalls": "fill", "callHierarchy/outgoingCalls": "",
	} {
		got := fmt.Sprint(e.request(method, map[string]any{"item": items[0]}))
		if !strings.Contains(got, want) {
			e.t.Errorf("%s gives %s", method, got)
		}
	}

	got := fmt.Sprint(e.request("workspace/symbol", map[string]any{"query": "more"}))
	if !strings.Contains(got, "name:more") {
		e.t.Errorf("symbols %s", got)
	}
}

// wantsEdits follows a change and then a close.
func (e *naming) wantsEdits() {
	e.t.Helper()

	e.session.notify("textDocument/didChange", map[string]any{
		textDocument:     map[string]any{uriKey: e.uri, verKey: 2},
		"contentChanges": []any{map[string]any{textField: "\n" + navSource}},
	})

	moved := navCursor(e.t, "+ mo|re")
	moved.Line++

	got := brief(e.t, e.request("textDocument/definition", e.at(moved)))
	if !slices.Equal(got, []string{"13:3"}) {
		e.t.Errorf("after a change: %q", got)
	}

	e.session.notify(
		"textDocument/didClose",
		map[string]any{textDocument: map[string]any{uriKey: e.uri}},
	)

	if result := e.ask("textDocument/definition", "+ mo|re"); result != nil {
		e.t.Errorf("a closed file: %v", result)
	}
}

func (e *naming) wantsHover() {
	e.t.Helper()

	other := filepath.Join(e.dir, "src", "other.rt")

	err := os.WriteFile(other, []byte(navSource), 0o600)
	if err != nil {
		e.t.Fatal(err)
	}

	said := e.hover(
		e.t.Context(),
		e.dir,
		other,
		strings.Index(navSource, "mystery().size")+len("mystery()."),
	)
	if !strings.HasPrefix(said, "Not certain") {
		e.t.Errorf("hover says %q", said)
	}

	if said := e.hover(
		e.t.Context(),
		e.dir,
		other,
		strings.Index(navSource, "more(cup"),
	); said != "" {
		e.t.Errorf("hover over a certain name says %q", said)
	}
}

func TestNamesOverTheProtocol(t *testing.T) {
	t.Parallel()

	names := nameProject(t)
	names.wants("textDocument/definition", "+ mo|re", "12:3")
	names.wants("textDocument/typeDefinition", "    c|up.size", "0:7")
	names.wants("textDocument/references", "fn mo|re", "12:3", "9:15")
	names.wants("textDocument/definition", "mystery().si|ze", "1:4 unknown", "5:4 unknown")

	if got := brief(t, names.ask("textDocument/documentHighlight", "fill(cu|p")); len(got) != 3 {
		t.Errorf("highlights of cup: %q", got)
	}

	names.wantsCallsAndSymbols()
	names.wantsEdits()
	names.wantsHover()
}
