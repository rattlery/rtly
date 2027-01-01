package lsp_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
)

type refactored struct {
	t       *testing.T
	session *editor
	uri     string
	text    string
}

type offered struct {
	Edit    *lsp.WorkspaceEdit `json:"edit"`
	Command *lsp.Command       `json:"command"`
	Title   string             `json:"title"`
	Kind    string             `json:"kind"`
}

func refactorProject(t *testing.T) *refactored {
	t.Helper()

	dir := t.TempDir()
	source := os.DirFS(filepath.Join("testdata", "refactor"))

	err := os.CopyFS(dir, source)
	if err != nil {
		t.Fatal(err)
	}

	data, err := fs.ReadFile(source, mainFile)
	if err != nil {
		t.Fatal(err)
	}

	made := &refactored{
		t: t, session: start(t, (*lsp.Server).ServeFeatures),
		uri:  uriOf(filepath.Join(dir, filepath.FromSlash(mainFile))),
		text: strings.ReplaceAll(string(data), "\r\n", "\n"),
	}
	made.session.initialize(map[string]any{})
	made.session.notify("textDocument/didOpen", open(made.uri, made.text))

	return made
}

// place is the position of a byte of an ASCII text.
func (r *refactored) place(offset int) lsp.Position {
	head := r.text[:offset]

	return lsp.Position{
		Line: strings.Count(head, "\n"), Character: offset - strings.LastIndexByte(head, '\n') - 1,
	}
}

// offers are the code actions of the first occurrence of the selection.
func (r *refactored) offers(selected string) []offered {
	r.t.Helper()

	start := strings.Index(r.text, selected)
	if start < 0 {
		r.t.Fatalf("no %q", selected)
	}

	asked := r.session.ask("textDocument/codeAction", map[string]any{
		"textDocument": document{URI: r.uri},
		rangeKey:       lsp.Range{Start: r.place(start), End: r.place(start + len(selected))},
		"context":      map[string]any{"diagnostics": []any{}},
	})

	for {
		message := r.session.next()
		if answered, ok := message["id"].(float64); !ok || int(answered) != asked {
			continue
		}

		var out []offered

		data, err := json.Marshal(message["result"])
		if err == nil {
			err = json.Unmarshal(data, &out)
		}

		if err != nil {
			r.t.Fatal(err)
		}

		return out
	}
}

func (r *refactored) take(selected, title string) offered {
	r.t.Helper()

	var titles []string

	for _, one := range r.offers(selected) {
		if one.Title == title {
			return one
		}

		titles = append(titles, one.Title)
	}

	r.t.Fatalf("no %q among %q", title, titles)

	return offered{Edit: nil, Command: nil, Title: "", Kind: ""}
}

// apply does what an editor does with the edit and tells the server.
func (r *refactored) apply(made offered) {
	r.t.Helper()

	edits := made.Edit.Changes[r.uri]
	if len(made.Edit.Changes) != 1 || len(edits) == 0 {
		r.t.Fatalf("%q changes %v", made.Title, made.Edit.Changes)
	}

	offset := func(at lsp.Position) int {
		lines := strings.SplitAfter(r.text, "\n")

		return len(strings.Join(lines[:at.Line], "")) + at.Character
	}

	slices.SortStableFunc(edits, func(one, other lsp.TextEdit) int {
		return offset(one.Range.Start) - offset(other.Range.Start)
	})

	var out strings.Builder

	done := 0

	for _, edit := range edits {
		out.WriteString(r.text[done:offset(edit.Range.Start)]) //nolint:revive // cannot fail
		out.WriteString(edit.NewText)                          //nolint:revive // cannot fail

		done = offset(edit.Range.End)
	}

	out.WriteString(r.text[done:]) //nolint:revive // cannot fail
	r.text = out.String()
	r.session.notify("textDocument/didChange", map[string]any{
		"textDocument": map[string]any{uriKey: r.uri, verKey: 2},
		changes:        []any{map[string]any{textField: r.text}},
	})
}

func TestRefactorActionsApplyAndUndo(t *testing.T) {
	t.Parallel()

	project := refactorProject(t)
	before := project.text

	made := project.take("size.area().saturating_mul(times)", "Extract variable")
	if made.Kind != "refactor.extract" {
		t.Errorf("kind %q", made.Kind)
	}

	project.apply(made)

	if !strings.Contains(project.text, "let value") {
		t.Fatalf("%q", project.text)
	}

	back := project.take("value", "Inline variable `value`")
	if back.Kind != "refactor.inline" {
		t.Errorf("kind %q", back.Kind)
	}

	project.apply(back)

	if project.text != before {
		t.Errorf("not the same bytes: %q", project.text)
	}
}

func TestRefactorNotesAreSaidAfterTheChange(t *testing.T) {
	t.Parallel()

	project := refactorProject(t)
	made := project.take("area().", "Inline function `area`")

	if made.Command == nil || made.Kind != "refactor.inline" {
		t.Fatalf("%+v", made)
	}

	project.session.ask("workspace/executeCommand", made.Command)

	if message := project.session.next(); message[methodField] != "window/showMessage" {
		t.Errorf("%v", message)
	}
}
