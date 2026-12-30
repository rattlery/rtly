package lsp_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/rattlery/rtly/internal/lsp"
)

type renames struct {
	t       *testing.T
	session *editor
	dir     string
	text    string
	said    []string
}

const previewing = `{"capabilities":{"workspace":{"workspaceEdit":{
	"documentChanges":true,"changeAnnotationSupport":{}}}}}`

const (
	mainFile  = libName
	proofFile = "proofs/Lib.antt"
)

// renameProject opens the project of testdata/rename with its main file in the editor.
func renameProject(t *testing.T, client string) *renames {
	t.Helper()

	made := &renames{t: t, session: nil, dir: t.TempDir(), text: "", said: nil}
	source := os.DirFS(filepath.Join("testdata", "rename"))

	var abilities map[string]any

	err := os.CopyFS(made.dir, source)
	if err == nil {
		err = json.Unmarshal([]byte(client), &abilities)
	}

	data, read := fs.ReadFile(source, mainFile)

	err = errors.Join(err, read)
	if err != nil {
		t.Fatal(err)
	}

	made.text = strings.ReplaceAll(string(data), "\r\n", "\n")
	made.session = start(t, (*lsp.Server).ServeFeatures)
	made.session.initialize(abilities)
	made.session.notify("textDocument/didOpen", open(made.uri(mainFile), made.text))

	return made
}

func (r *renames) uri(name string) string {
	return uriOf(filepath.Join(r.dir, filepath.FromSlash(name)))
}

// request sends a request and keeps the messages the server shows before it answers.
func (r *renames) request(method string, params any) any {
	r.t.Helper()

	asked := r.session.ask(method, params)

	for {
		message := r.session.next()
		if message[methodField] == "window/showMessage" {
			r.said = append(r.said, fmt.Sprint(message["params"]))

			continue
		}

		if answered, ok := message["id"].(float64); ok && int(answered) == asked {
			return message["result"]
		}
	}
}

// at is the parameters of a request at the "|" in the marker, in the main file.
func (r *renames) at(marker string, more map[string]any) map[string]any {
	r.t.Helper()

	text := r.text
	before, after, _ := strings.Cut(marker, "|")

	offset := strings.Index(text, before+after)
	if offset < 0 {
		r.t.Fatalf("no %q", marker)
	}

	head := text[:offset+len(before)]
	line := head[strings.LastIndexByte(head, '\n')+1:]
	position := lsp.Position{
		Line: strings.Count(head, "\n"), Character: len(utf16.Encode([]rune(line))),
	}
	params := map[string]any{}
	maps.Copy(params, more)

	data, err := json.Marshal(pointed{
		TextDocument: document{URI: r.uri(mainFile)}, Position: position,
		Range: lsp.Range{Start: position, End: position},
	})
	if err == nil {
		err = json.Unmarshal(data, &params)
	}

	if err != nil {
		r.t.Fatal(err)
	}

	return params
}

type document struct {
	URI string `json:"uri"`
}

type pointed struct {
	TextDocument document     `json:"textDocument"`
	Position     lsp.Position `json:"position"`
	Range        lsp.Range    `json:"range"`
}

type labelled struct {
	Label string `json:"label"`
}

type noted struct {
	AnnotationID string    `json:"annotationId"`
	NewText      string    `json:"newText"`
	Range        lsp.Range `json:"range"`
}

type changedDocument struct {
	TextDocument document `json:"textDocument"`
	Edits        []noted  `json:"edits"`
}

type answered struct {
	Changes     map[string][]lsp.TextEdit `json:"changes"`
	Annotations map[string]labelled       `json:"changeAnnotations"`
	Documents   []changedDocument         `json:"documentChanges"`
}

func decoded(t *testing.T, result any) answered {
	t.Helper()

	data, err := json.Marshal(result)

	var out answered

	if err == nil {
		err = json.Unmarshal(data, &out)
	}

	if err != nil {
		t.Fatal(err)
	}

	return out
}

// listed is each edit as "file:line new text", with the label of those that need a yes.
func (r *renames) listed(result any) []string {
	r.t.Helper()

	got := decoded(r.t, result)
	out := []string{}
	line := func(uri string, at lsp.Range, text string) string {
		_, name, _ := strings.Cut(uri, filepath.Base(r.dir)+"/")

		return name + ":" + strconv.Itoa(at.Start.Line+1) + " " + text
	}

	for uri, edits := range got.Changes {
		for _, edit := range edits {
			out = append(out, line(uri, edit.Range, edit.NewText))
		}
	}

	for _, document := range got.Documents {
		for _, edit := range document.Edits {
			one := line(document.TextDocument.URI, edit.Range, edit.NewText)
			if label := got.Annotations[edit.AnnotationID].Label; label != "Rename" {
				one += " [" + label + "]"
			}

			out = append(out, one)
		}
	}

	slices.Sort(out)

	return out
}

func (r *renames) renamed(marker, name string, want ...string) {
	r.t.Helper()

	got := r.listed(r.request("textDocument/rename", r.at(marker, map[string]any{"newName": name})))

	slices.Sort(want)

	if !slices.Equal(got, want) {
		r.t.Errorf("renaming at %s to %s:\n%s", marker, name, strings.Join(got, "\n"))
	}
}

func (r *renames) warned(want string) {
	r.t.Helper()

	if !slices.ContainsFunc(r.said, func(one string) bool { return strings.Contains(one, want) }) {
		r.t.Errorf("nothing says %q: %q", want, r.said)
	}

	r.said = nil
}

func TestRename(t *testing.T) {
	t.Parallel()

	made := renameProject(t, previewing)
	made.renamed("fn help|er", "aid",
		"src/lib.rt:12 aid",
		"src/lib.rt:27 aid",
		"src/lib.rt:28 aid [Check: inside a string]",
		"src/lib.rt:8 aid [Check: inside a macro: names that macros make are not seen]",
		"src/lib.rt:8 aid [Check: inside a macro: names that macros make are not seen]")
	made.warned("names that macros make are not seen")
	made.renamed("fn fir|st", "head",
		"proofs/Lib.antt:1 head", "proofs/Lib.antt:3 head", "proofs/Lib.antt:3 head",
		"proofs/Lib.antt:4 head", "src/lib.rt:17 head", "src/lib.rt:27 head")
	made.renamed("y: 2 };\n    let Point { x, |y", "height",
		"src/lib.rt:26 y: height", "src/lib.rt:27 height")
	made.renamed("Point { x, |y: 2", "height",
		"src/lib.rt:25 height", "src/lib.rt:26 height: y", "src/shapes.rt:3 height",
		"src/shapes.rt:19 height")
	made.warned("y is public")
	made.renamed("fn help|er", "main", "src/lib.rt:12 main", "src/lib.rt:27 main",
		"src/lib.rt:28 main [Check: inside a string]",
		"src/lib.rt:8 main [Check: inside a macro: names that macros make are not seen]",
		"src/lib.rt:8 main [Check: inside a macro: names that macros make are not seen]")
	made.warned("main is already a name here")
	made.renamed("let x = 1;\n    let p = Point { |x", "match",
		"src/lib.rt:24 match", "src/lib.rt:25 x: match")
	made.warned("match is a keyword or not a name")

	if at := made.request("textDocument/prepareRename", made.at("fn help|er", nil)); at == nil {
		t.Error("helper cannot be renamed")
	}

	if at := made.request("textDocument/prepareRename", made.at("print|ln!", nil)); at != nil {
		t.Errorf("println can be renamed: %v", at)
	}
}

func TestRenameWithoutPreview(t *testing.T) {
	t.Parallel()

	made := renameProject(t, "{}")
	made.renamed("fn help|er", "aid", "src/lib.rt:12 aid", "src/lib.rt:27 aid")
	made.warned("not changed, check by hand: lib.rt:")
}

func TestRenameReadsTheDiskAgain(t *testing.T) {
	t.Parallel()

	made := renameProject(t, previewing)
	made.renamed("Point { x, |y: 2", "height",
		"src/lib.rt:25 height", "src/lib.rt:26 height: y", "src/shapes.rt:3 height",
		"src/shapes.rt:19 height")

	// No file event is sent for this.
	const closed = "src/shapes.rt"

	root, err := os.OpenRoot(made.dir)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		failed := root.Close()
		if failed != nil {
			t.Error(failed)
		}
	})

	text, err := root.ReadFile(closed)
	if err == nil {
		err = root.WriteFile(closed, append([]byte("// one new line\n"), text...), 0o600)
	}

	if err != nil {
		t.Fatal(err)
	}

	made.renamed("Point { x, |y: 2", "height",
		"src/lib.rt:25 height", "src/lib.rt:26 height: y", "src/shapes.rt:4 height",
		"src/shapes.rt:20 height")
}

func TestModAndUseLinesFollowAFile(t *testing.T) {
	t.Parallel()

	made := renameProject(t, previewing)
	moved := func(target string, want ...string) {
		t.Helper()

		got := made.listed(made.request("workspace/willRenameFiles", map[string]any{
			"files": []any{map[string]any{
				"oldUri": made.uri("src/shapes.rt"), "newUri": made.uri(target),
			}},
		}))

		slices.Sort(want)

		if !slices.Equal(got, want) {
			t.Errorf("moving to %s:\n%s", target, strings.Join(got, "\n"))
		}
	}

	moved("src/forms.rt",
		"src/lib.rt:2 forms", "src/lib.rt:4 forms", "src/lib.rt:28 forms",
		"src/shapes.rt:15 forms")
	moved("src/geo/shapes.rt",
		"src/geo.rt:1 pub mod shapes;\n", "src/lib.rt:2 ", "src/lib.rt:4 crate::geo::shapes",
		"src/lib.rt:28 crate::geo::shapes", "src/shapes.rt:15 crate::geo::shapes")
}

func TestQuickFixes(t *testing.T) {
	t.Parallel()

	made := renameProject(t, previewing)

	for marker, want := range map[string]string{
		"= peri|meter(x)": "Add use crate::shapes::perimeter;",
		"= help|ar(x)":    "Change to helper",
	} {
		actions, ok := made.request("textDocument/codeAction", made.at(marker, nil)).([]any)
		if !ok {
			t.Fatalf("no actions at %s", marker)
		}

		titles := make([]string, 0, len(actions))

		for _, one := range actions {
			titles = append(titles, fmt.Sprint(one))
		}

		if !strings.Contains(strings.Join(titles, " "), want) {
			t.Errorf("at %s: %q, not %q", marker, titles, want)
		}
	}
}
