package lsp_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/lsp"
)

const (
	cursor     = "▮"
	completion = "textDocument/completion"
)

type cursorCase struct {
	Name  string   `json:"name"`
	File  string   `json:"file"`
	Typed string   `json:"typed"`
	First []string `json:"first"`
}

// typing is an editor on a copy of testdata/typing, with its package locked.
type typing struct {
	*editor

	texts    map[string]string
	versions map[string]int
	dir      string
}

func typingProject(t *testing.T) *typing {
	t.Helper()

	dir := t.TempDir()
	texts := map[string]string{}

	put := func(name, text string) {
		path := filepath.Join(dir, filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(path), 0o700)
		if err == nil {
			err = os.WriteFile(path, []byte(text), 0o600)
		}

		if err != nil {
			t.Fatal(err)
		}
	}

	for name, target := range map[string]string{
		"src/lib.rt": "src/lib.rt", "src/shapes.rt": "src/shapes.rt",
		"specs/Lib.antt": "specs/Lib.antt", "proofs/Lib.antt": "proofs/Lib.antt",
		"locked/src/lib.rt":  ".rtly/pkgs/github.com/rattlery/hex/" + libVersion + "/src/lib.rt",
		"locked/BUILD.bazel": ".rtly/pkgs/github.com/rattlery/hex/" + libVersion + "/BUILD.bazel",
	} {
		data, err := os.ReadFile(filepath.Join("testdata", "typing", filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}

		texts[name] = strings.ReplaceAll(string(data), "\r\n", "\n")
		put(target, texts[name])
	}

	put("rtly.toml", "[package]\nname = \"github.com/rattlery/shapes\"\n")
	put(lock.FileName, string(lock.File{Packages: []lock.Package{{
		Name: "github.com/rattlery/hex", Version: libVersion, SHA256: strings.Repeat("0", 64),
		Publisher: "", Signed: "", Module: "", Index: 0, Direct: true,
	}}}.Encode()))

	made := &typing{
		editor: start(t, (*lsp.Server).ServeFeatures),
		texts:  texts, versions: map[string]int{}, dir: dir,
	}
	made.initialize(map[string]any{"rootUri": uriOf(dir)})

	return made
}

func (e *typing) uri(name string) string {
	return uriOf(filepath.Join(e.dir, filepath.FromSlash(name)))
}

// edit puts the text into the file, opening it the first time.
func (e *typing) edit(name, text string) {
	e.t.Helper()

	e.versions[name]++
	if e.versions[name] == 1 {
		e.notify("textDocument/didOpen", open(e.uri(name), text))

		return
	}

	e.notify("textDocument/didChange", map[string]any{
		textDocument:     map[string]any{uriKey: e.uri(name), "version": e.versions[name]},
		"contentChanges": []any{map[string]any{textField: text}},
	})
}

// result asks and skips what the server says in between.
func (e *typing) result(method string, params any) any {
	e.t.Helper()

	id := e.ask(method, params)

	for {
		message := e.next()
		if got, ok := message["id"].(float64); !ok || int(got) != id ||
			message[methodField] != nil {
			continue
		}

		if message["error"] != nil {
			e.t.Fatal(message["error"])
		}

		return message["result"]
	}
}

// at is the request for a place: the text before and after the cursor mark.
func (e *typing) at(name, marked string) map[string]any {
	e.t.Helper()

	before, after, _ := strings.Cut(marked, cursor)
	e.edit(name, before+after)

	line := strings.Count(before, "\n")
	character := 0

	for _, char := range before[strings.LastIndexByte(before, '\n')+1:] {
		character += len([]rune{char})
		if char > 0xffff {
			character++
		}
	}

	return map[string]any{
		textDocument: map[string]any{uriKey: e.uri(name)},
		position:     map[string]any{lineKey: line, charKey: character},
	}
}

func (e *typing) typed(name, typed string) string {
	return e.texts[name] + "\n" + typed
}

// items are the completions at the mark that have a label, in the order an editor shows them.
func (e *typing) items(name, marked string) []map[string]any {
	e.t.Helper()

	got := e.result(completion, e.at(name, marked))

	list, ok := got.([]any)
	if !ok && got != nil {
		e.t.Fatal("want a list, got", got)
	}

	out := make([]map[string]any, 0, len(list))

	for _, one := range list {
		if item, ok := one.(map[string]any); ok {
			out = append(out, item)
		}
	}

	slices.SortStableFunc(out, func(one, other map[string]any) int {
		return strings.Compare(fmt.Sprint(one["sortText"]), fmt.Sprint(other["sortText"]))
	})

	return out
}

func labels(items []map[string]any) []string {
	out := make([]string, 0, len(items))
	for _, one := range items {
		out = append(out, fmt.Sprint(one["label"]))
	}

	return out
}

// loaded waits until the locked package has been read.
func (e *typing) loaded() {
	e.t.Helper()

	for range 200 {
		if len(e.items("src/lib.rt", e.typed("src/lib.rt", "fn f() {\n    encode_h▮"))) > 0 {
			return
		}

		time.Sleep(20 * time.Millisecond)
	}

	e.t.Fatal("the project was not read")
}

func TestCompletionAtCursors(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile(filepath.Join("testdata", "typing", "cases.json"))
	if err != nil {
		t.Fatal(err)
	}

	var cases []cursorCase

	err = json.Unmarshal(data, &cases)
	if err != nil {
		t.Fatal(err)
	}

	if len(cases) < 60 {
		t.Fatalf("want 60 cases, got %d", len(cases))
	}

	editor := typingProject(t)
	editor.loaded()

	for _, one := range cases {
		got := labels(editor.items(one.File, editor.typed(one.File, one.Typed)))

		switch {
		case len(one.First) == 0 && len(got) > 0:
			t.Errorf("%s: want nothing, got %q", one.Name, got[:min(len(got), 5)])
		case len(got) < len(one.First) || !slices.Equal(got[:len(one.First)], one.First):
			t.Errorf("%s: want %q first, got %q", one.Name, one.First, got[:min(len(got), 6)])
		default:
		}
	}
}

func TestAcceptingAddsOneUseLine(t *testing.T) {
	t.Parallel()

	editor := typingProject(t)
	editor.loaded()

	text := editor.typed("src/lib.rt", "fn f() {\n    perim▮")

	first := editor.items("src/lib.rt", text)[0]
	added, ok := first["additionalTextEdits"].([]any)

	if !ok || len(added) != 1 ||
		!strings.Contains(fmt.Sprint(added[0]), "use crate::shapes::perimeter;\n") {
		t.Fatalf("want one use line, got %v", first)
	}

	if !strings.Contains(fmt.Sprint(added[0]), "line:1") {
		t.Errorf("want the line behind the last use line, got %v", added[0])
	}

	for _, line := range []string{"use crate::shapes::perimeter;\n", "use crate::shapes::*;\n"} {
		again := editor.items("src/lib.rt", line+text)[0]
		if again["label"] != "perimeter" || again["additionalTextEdits"] != nil {
			t.Errorf("%q: want no second use line, got %v", line, again)
		}
	}
}

func TestAcceptingAddsAUseLineByTheCrateName(t *testing.T) {
	t.Parallel()

	editor := typingProject(t)
	editor.loaded()

	locked := editor.typed("src/lib.rt", "fn f() {\n    encode▮")

	first := editor.items("src/lib.rt", locked)[0]
	if !strings.Contains(fmt.Sprint(first["additionalTextEdits"]), "use hex::encode_hex;") {
		t.Errorf("want a use line by the crate name, got %v", first)
	}

	again := editor.items("src/lib.rt", "use hex::encode_hex;\n"+locked)[0]
	if again["label"] != "encode_hex" || again["additionalTextEdits"] != nil {
		t.Errorf("want no second use line, got %v", again)
	}
}

func TestSymbolsByName(t *testing.T) {
	t.Parallel()

	editor := typingProject(t)

	all, ok := editor.result("rattlery/symbols", map[string]any{}).([]any)
	if !ok || len(all) < 40 {
		t.Fatalf("want the symbols, got %v", all)
	}

	want := map[string]any{"symbol": "→", "name": "rightwards arrow", "input": `\to`}
	if !slices.ContainsFunc(
		all,
		func(one any) bool { return fmt.Sprint(one) == fmt.Sprint(want) },
	) {
		t.Errorf("want %v among %v", want, all)
	}

	editor.edit("src/lib.rt", "fn f(a: u32)\n    requires { a ≤ 4 }\n{}\n")

	hover := fmt.Sprint(editor.result("textDocument/hover", map[string]any{
		textDocument: map[string]any{uriKey: editor.uri("src/lib.rt")},
		position:     map[string]any{lineKey: 1, charKey: 17},
	}))
	if !strings.Contains(hover, `\le`) {
		t.Errorf("want how to type it, got %s", hover)
	}
}

func TestParametersWhileTyping(t *testing.T) {
	t.Parallel()

	editor := typingProject(t)
	editor.loaded()

	for _, one := range []struct {
		typed  string
		active string
		want   []string
	}{
		{
			"fn f() {\n    clamp(1, ▮",
			"activeParameter:1",
			[]string{"value: u32", "low: u32", "requires", "low ≤ high", "Ensures"},
		},
		{"fn f() {\n    perimeter(▮)\n}", "activeParameter:0", []string{"of: Square", "The way round"}},
		{"fn f() {\n    clamp(double(2), 3, ▮", "activeParameter:2", []string{"high: u32"}},
		{"fn f() {\n    clamp(double(▮", "activeParameter:0", []string{"fn double"}},
	} {
		got := fmt.Sprint(editor.result("textDocument/signatureHelp",
			editor.at("src/lib.rt", editor.typed("src/lib.rt", one.typed))))
		for _, want := range append(one.want, one.active) {
			if !strings.Contains(strings.ToLower(got), strings.ToLower(want)) {
				t.Errorf("%q: want %q in %s", one.typed, want, got)
			}
		}
	}

	got := editor.result("textDocument/signatureHelp", editor.at("src/lib.rt", "fn f(▮"))
	if got != nil {
		t.Errorf("want nothing in a declaration, got %v", got)
	}
}

// formatted is the text once the edits for the typed character are made.
func (e *typing) formatted(marked, typed string) string {
	e.t.Helper()

	params := e.at("src/lib.rt", marked)
	params["ch"] = typed
	params["options"] = map[string]any{"tabSize": 4, "insertSpaces": true}
	edits, ok := e.result("textDocument/onTypeFormatting", params).([]any)

	if !ok {
		e.t.Fatal("want a list of edits")
	}

	text := strings.Replace(marked, cursor, "", 1)

	for _, one := range slices.Backward(edits) {
		data, err := json.Marshal(one)
		if err != nil {
			e.t.Fatal(err)
		}

		var edit lsp.TextEdit

		err = json.Unmarshal(data, &edit)
		if err != nil {
			e.t.Fatal(err)
		}

		from := offsetOf(text, edit.Range.Start)
		to := offsetOf(text, edit.Range.End)
		text = text[:from] + edit.NewText + text[to:]
	}

	return text
}

func offsetOf(text string, spot lsp.Position) int {
	offset := 0

	for range spot.Line {
		offset += strings.IndexByte(text[offset:], '\n') + 1
	}

	units := 0

	for index, char := range text[offset:] {
		if units >= spot.Character {
			return offset + index
		}

		units++
		if char > 0xffff {
			units++
		}
	}

	return len(text)
}

func TestTypingSymbolsAndIndentation(t *testing.T) {
	t.Parallel()

	editor := typingProject(t)

	for number, one := range []struct{ typed, marked, want string }{
		{" ", "requires { a \\le ▮b }", "requires { a ≤ b }"},
		{" ", "// a \\to ▮", "// a \\to "},
		{" ", "let a = \"\\to ▮\";", "let a = \"\\to \";"},
		{" ", "a \\nothing ▮", "a \\nothing "},
		{"\n", "fn f() {\n▮\n}\n", "fn f() {\n    \n}\n"},
		{"\n", "fn f() {\n▮\n", "fn f() {\n    \n}\n"},
		{"\n", "mod m {\n    fn f() {\n▮\n}\n", "mod m {\n    fn f() {\n        \n    }\n}\n"},
		{"\n", "fn f(a: u32)\n▮", "fn f(a: u32)\n    "},
		{"\n", "fn f(a: u32)\n    requires { true }\n▮", "fn f(a: u32)\n    requires { true }\n    "},
		{"\n", "fn f(a: u32)\n    requires { true }\n▮{\n}\n", "fn f(a: u32)\n    requires { true }\n{\n}\n"},
		{"\n", "fn f() {\n    let x = [\n▮\n    ];\n}\n", "fn f() {\n    let x = [\n        \n    ];\n}\n"},
		{"}", "fn f() {\n    one();\n    }▮\n", "fn f() {\n    one();\n}\n"},
		{"}", "fn f() {\n    if a { b }▮\n}\n", "fn f() {\n    if a { b }\n}\n"},
		{"\n", "fn f() {\n    a\n▮\n}\n", "fn f() {\n    a\n\n}\n"},
	} {
		if got := editor.formatted(one.marked, one.typed); got != one.want {
			t.Errorf("%s: got %q, want %q", strconv.Itoa(number), got, one.want)
		}
	}
}

// slips waits for the next marks of the file.
func (e *typing) slips(text string) []string {
	e.t.Helper()
	e.edit("src/lib.rt", text)

	for {
		message := e.next()
		params, ok := message["params"].(map[string]any)

		if !ok || message[methodField] != published || params[uriKey] != e.uri("src/lib.rt") {
			continue
		}

		out := []string{}

		list, listed := params["diagnostics"].([]any)
		if !listed {
			e.t.Fatal("want diagnostics, got", params)
		}

		for _, one := range list {
			if found, ok := one.(map[string]any); ok && found["source"] == "rattlery syntax" {
				out = append(out, fmt.Sprint(found["message"]))
			}
		}

		return out
	}
}

func TestSlipsAreMarkedAtOnce(t *testing.T) {
	t.Parallel()

	editor := typingProject(t)

	for _, one := range []struct {
		text string
		want []string
	}{
		{"fn f() {\n    g(1;\n}\n", []string{"this ( is never closed"}},
		{"fn f() {\n    one();\n", []string{"this { is never closed"}},
		{"fn f() {}\n}\n", []string{"nothing opens this }"}},
		{"fn f() {\n    let a = \"x;\n}\n", []string{"this { is never closed", "this text is never closed"}},
		{
			"fn f()\n    requries { true }\n{\n}\n",                     //nolint:misspell // the slip under test
			[]string{"unknown clause requries, did you mean requires?"}, //nolint:misspell // the same
		},
		{
			"fn f()\n    requires { true }\n    ensure { true }\n{\n}\n",
			[]string{"unknown clause ensure, did you mean ensures?"},
		},
		{"fn f() {\n    requires { true }\n}\n", []string{"requires goes between the signature and the body"}},
		{"fn f() {\n}\nensures { true }\n", []string{"ensures goes between the signature and the body"}},
	} {
		got := editor.slips(one.text)
		if !slices.Equal(got, one.want) {
			t.Errorf("%q: got %q, want %q", one.text, got, one.want)
		}

		if clean := editor.slips("fn f() {}\n"); len(clean) > 0 {
			t.Errorf("want the marks gone, got %q", clean)
		}
	}
}
