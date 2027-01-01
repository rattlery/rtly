package lsp_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/lsp"
)

const (
	viewMethod   = "rattlery/view"
	hoverMethod  = "textDocument/hover"
	position     = "position"
	commandField = "command"
)

func TestNoMethodCommandOrViewHasTwoOwners(t *testing.T) {
	t.Parallel()

	server := lsp.New("dev", lsp.Child{Program: ""}, filepath.Dir)
	lsp.Commands(server)
	lsp.ServeToml(server, nil)
	server.ServeFeatures()

	if got := server.Clashes(); len(got) != 0 {
		t.Error("claimed twice:", got)
	}

	one := lsp.Feature{
		Hover: nil, Complete: nil, Actions: nil, Lenses: nil, Hints: nil, Changed: nil,
		Langs: nil, Job: lsp.Look,
		Requests: map[string]lsp.Handler{"textDocument/definition": nil, hoverMethod: nil},
		Commands: map[string]lsp.Handler{lsp.CommandAdd: nil},
		Views: map[string]func(context.Context, lsp.ViewAsk) (lsp.Page, error){
			"goals": nil,
		},
	}
	server.Register(one)
	server.Register(one)

	want := []string{"textDocument/definition", hoverMethod, lsp.CommandAdd, "goals"}
	if got := server.Clashes(); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func blankLens() lsp.Lens {
	start := lsp.Position{Line: 0, Character: 0}

	return lsp.Lens{Command: nil, Range: lsp.Range{Start: start, End: start}}
}

func named(server *lsp.Server, name string, job lsp.Job) lsp.Feature {
	return lsp.Feature{
		Requests: nil,
		Langs:    []string{lsp.LanguageAntt, "toml"},
		Job:      job,
		Hover:    func(context.Context, lsp.Place) string { return name },
		Complete: func(context.Context, lsp.Place) []lsp.Completion {
			return []lsp.Completion{
				{
					TextEdit:   nil,
					Label:      name,
					Detail:     "",
					SortText:   "",
					InsertText: "",
					Kind:       0,
					Format:     0,
				},
			}
		},
		Lenses: func(context.Context, lsp.Place) []lsp.Lens { return []lsp.Lens{blankLens()} },
		Actions: func(context.Context, lsp.Place, ide.Span) []lsp.Action {
			return []lsp.Action{
				{Edit: nil, Command: nil, Title: name, Kind: "", Preferred: false},
			}
		},
		Hints: func(context.Context, lsp.Place, ide.Span) []lsp.Hint {
			return []lsp.Hint{{
				Label: name, Tooltip: "", Position: blankLens().Range.Start,
				PaddingLeft: false, PaddingRight: false,
			}}
		},
		Changed: func(_ context.Context, at lsp.Place) {
			server.Publish(name, at.Doc.URI, []lsp.Diagnostic{{
				Code: "", Source: name, Message: name, Range: blankLens().Range, Severity: 1,
			}})
			server.Refresh("view:goals")
		},
		Commands: map[string]lsp.Handler{
			"test." + name: func(context.Context, json.RawMessage) (any, error) { return name, nil },
		},
		Views: map[string]func(context.Context, lsp.ViewAsk) (lsp.Page, error){
			name: func(_ context.Context, ask lsp.ViewAsk) (lsp.Page, error) {
				return lsp.Page{
					Title:    ask.ID,
					Markdown: "",
					AsOf:     "",
					Took:     "",
					TookAt:   0,
					Nodes:    nil,
				}, nil
			},
		},
	}
}

func both(t *testing.T) *editor {
	t.Helper()

	return start(t, func(server *lsp.Server) {
		lsp.Commands(server)
		server.Register(named(server, "first", lsp.Look))
		server.Register(named(server, "second", lsp.Packages))
	})
}

func (e *editor) until(method string) string {
	for {
		got := e.next()
		if got[methodField] == method {
			body, err := json.Marshal(got)
			if err != nil {
				e.t.Fatal(err)
			}

			return string(body)
		}
	}
}

func (e *editor) answer(method string, params any) string {
	id := e.ask(method, params)

	for {
		got := e.next()
		if got[methodField] != nil || got["id"] != float64(id) {
			continue
		}

		body, err := json.Marshal(got["result"])
		if err != nil {
			e.t.Fatal(err)
		}

		return string(body)
	}
}

func inOrder(t *testing.T, got string, words ...string) {
	t.Helper()

	last := -1

	for _, word := range words {
		at := strings.Index(got, word)
		if at <= last {
			t.Errorf("%q is not after what came before it in %s", word, got)
		}

		last = at
	}
}

func TestFeaturesAreJoinedInOrderOfRegistration(t *testing.T) {
	t.Parallel()

	session := both(t)
	session.initialize(map[string]any{})

	uri := uriOf(filepath.Join(t.TempDir(), "goal.antt"))
	session.notify("textDocument/didOpen", open(uri, "fn a() {}"))

	where := map[string]any{
		textDocument: map[string]any{uriKey: uri},
		position:     map[string]any{lineKey: 0, charKey: 3},
	}

	inOrder(t, session.answer(hoverMethod, where), "first", "second")
	inOrder(t, session.answer("textDocument/completion", where), "first", "second")
	inOrder(t, session.answer("textDocument/codeAction", where), "first", "second")
	inOrder(t, session.answer("textDocument/inlayHint", where), "first", "second")
	inOrder(t, session.answer(viewMethod, map[string]any{"id": "second"}), "second")
	inOrder(
		t,
		session.answer("workspace/executeCommand", map[string]any{commandField: "test.first"}),
		"first",
	)

	if got := session.answer("textDocument/codeLens", where); strings.Count(got, "range") != 2 {
		t.Error("lenses:", got)
	}
}

func TestEachSourceKeepsItsDiagnostics(t *testing.T) {
	t.Parallel()

	session := both(t)
	session.initialize(map[string]any{})

	uri := uriOf(filepath.Join(t.TempDir(), "goal.antt"))
	session.notify("textDocument/didOpen", open(uri, ""))

	seen := ""
	for !strings.Contains(seen, "first") || !strings.Contains(seen, "second") {
		seen = session.until("textDocument/publishDiagnostics")
	}
}

func TestAnotherExtensionLeavesOnlyThePackages(t *testing.T) {
	t.Parallel()

	for _, one := range []struct {
		options map[string]any
		both    bool
	}{
		{options: map[string]any{"language": "off"}, both: false},
		{options: map[string]any{"others": []string{"other.rattle"}}, both: false},
		{options: map[string]any{"language": "on", "others": []string{"other.rattle"}}, both: true},
	} {
		session := both(t)
		session.initialize(map[string]any{initOptions: one.options})

		uri := uriOf(filepath.Join(t.TempDir(), "goal.antt"))
		session.notify("textDocument/didOpen", open(uri, ""))

		got := session.answer(hoverMethod, map[string]any{
			textDocument: map[string]any{uriKey: uri},
			position:     map[string]any{lineKey: 0, charKey: 0},
		})
		if strings.Contains(got, "first") != one.both || !strings.Contains(got, "second") {
			t.Error(one.options, got)
		}
	}
}
