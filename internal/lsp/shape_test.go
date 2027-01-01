package lsp_test

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/rattlery/rtly/internal/lsp"
)

//nolint:gochecknoglobals // a flag of the test binary
var updateShape = flag.Bool("update-shape", false, "write the shape snapshots again")

const (
	shapeGeneral = "general"
	positionKey  = "positionEncodings"
)

type shapeSession struct {
	*editor

	dir string
}

func shapeEditor(t *testing.T, encoding string, files map[string]string) *shapeSession {
	t.Helper()

	dir := t.TempDir()
	for name, text := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(full), 0o750)
		if err != nil {
			t.Fatal(err)
		}

		put(t, full, text)
	}

	session := &shapeSession{
		editor: start(t, func(s *lsp.Server) { s.ServeFeatures() }), dir: dir,
	}
	session.initialize(map[string]any{rootKey: uriOf(dir), abilities: map[string]any{
		shapeGeneral: map[string]any{positionKey: []string{encoding}},
	}})

	for name, text := range files {
		session.notify("textDocument/didOpen", open(session.uri(name), text))
	}

	return session
}

func (s *shapeSession) uri(name string) string {
	return uriOf(filepath.Join(s.dir, filepath.FromSlash(name)))
}

// result asks and reads the result into out, past what the server says of itself.
func (s *shapeSession) result(method string, params map[string]any, out any) {
	s.t.Helper()

	id := s.ask(method, params)

	for {
		message := s.next()
		if got, ok := message["id"].(float64); !ok || int(got) != id || message["method"] != nil {
			continue
		}

		body, err := json.Marshal(message["result"])
		if err != nil {
			s.t.Fatal(err)
		}

		if message["error"] != nil {
			s.t.Fatalf("%s: %v", method, message["error"])
		}

		err = json.Unmarshal(body, out)
		if err != nil {
			s.t.Fatal(err)
		}

		return
	}
}

func (s *shapeSession) of(method, name string, out any) {
	s.t.Helper()
	s.result(method, map[string]any{textDocument: map[string]any{uriKey: s.uri(name)}}, out)
}

type foldGot struct {
	Kind      string `json:"kind"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
}

func (s *shapeSession) folds(name string) []string {
	s.t.Helper()

	var got []foldGot

	s.of("textDocument/foldingRange", name, &got)

	out := make([]string, 0, len(got))
	for _, one := range got {
		out = append(out, fmt.Sprintf("fold %d-%d %s", one.StartLine+1, one.EndLine+1, one.Kind))
	}

	return out
}

// colours reads the tokens back as line, column, text, type and modifiers.
func (s *shapeSession) colours(name, text string) []string {
	s.t.Helper()

	var got struct {
		Data []int `json:"data"`
	}

	s.of("textDocument/semanticTokens/full", name, &got)

	types := []string{
		"namespace", "type", "struct", "enum", "enumMember", "interface", "parameter", "variable",
		"property", "function", "method", "macro",
	}
	modifiers := []string{"declaration", "readonly", "ghost", "proof", "hole"}
	lines := strings.Split(text, "\n")
	line, column := 0, 0

	var out []string

	for token := range slices.Chunk(got.Data, 5) {
		if token[0] > 0 {
			line, column = line+token[0], 0
		}

		column += token[1]
		one := []string{
			fmt.Sprintf("%d:%d", line+1, column),
			utf16Text(lines[line], column, token[2]), types[token[3]],
		}

		for bit, modifier := range modifiers {
			if token[4]&(1<<bit) != 0 {
				one = append(one, modifier)
			}
		}

		out = append(out, strings.Join(one, " "))
	}

	return out
}

func utf16Text(line string, column, length int) string {
	wide := utf16.Encode([]rune(line))

	return string(utf16.Decode(wide[column : column+length]))
}

func shapeSource(t *testing.T, name string) string {
	t.Helper()

	//nolint:gosec // the test names its own files
	text, err := os.ReadFile(filepath.Join("testdata", "shape", name))
	if err != nil {
		t.Fatal(err)
	}

	return string(text)
}

func TestShapeFoldsAndColoursAsRecorded(t *testing.T) {
	t.Parallel()

	for _, one := range []string{
		"crc32.rt", "utf8.rt", "semver.rt", "twin.rt", "specs.antt", "invariants.antt",
		"proofs.antt",
	} {
		t.Run(one, func(t *testing.T) {
			t.Parallel()

			text := shapeSource(t, one)
			name := "src/" + one

			if strings.HasSuffix(one, ".antt") {
				name = "proofs/" + one
			}

			session := shapeEditor(t, utf16Name, map[string]string{name: text})
			got := strings.Join(
				append(session.folds(name), session.colours(name, text)...), "\n",
			) + "\n"
			golden := filepath.Join("testdata", "shape", one+".golden")

			if *updateShape {
				put(t, golden, got)
			}

			if want := shapeSource(t, one+".golden"); got != want {
				t.Errorf("%s differs:\n%s", golden, got)
			}
		})
	}
}

const shapeCalls = `use super::other::limit;

// The first line of a note.
// See src/other.rt and github.com/acme/widgets.
fn clamp(value: u64, limit: u64) -> (result: u64)
    requires { value < 10 }
    ensures { result ≤ limit }
{
    if value < limit {
        value
    } else {
        limit
    }
}

struct Box {
    size: u64,
}

impl Box {
    fn grow(&mut self, by: u64) {
        todo!()
    }
}

fn main(limit: u64) {
    let amount = 3;
    let a = clamp(amount, limit);
    let b = clamp(9, f(a, b));
    let mut c = Box { size: 1 };
    c.grow(2);
    ghost {
        unimplemented!("𝔸")
    }
}
`

func callsEditor(t *testing.T, encoding string) *shapeSession {
	t.Helper()

	return shapeEditor(t, encoding, map[string]string{
		manifestFile:   "",
		libName:        shapeCalls,
		"src/other.rt": "pub fn limit() -> u64 {\n    1\n}\n",
	})
}

const libName = "src/lib.rt"

func TestShapeOutlineMarksContracts(t *testing.T) {
	t.Parallel()

	type symbol struct {
		Name     string   `json:"name"`
		Detail   string   `json:"detail"`
		Children []symbol `json:"children"`
	}

	var got []symbol

	callsEditor(t, utf16Name).of("textDocument/documentSymbol", libName, &got)

	var names []string

	for _, one := range got {
		names = append(names, one.Name+" "+one.Detail)
		for _, child := range one.Children {
			names = append(names, one.Name+"."+child.Name)
		}
	}

	want := "clamp states requires, ensures|Box |Box.size|impl Box |impl Box.grow|main "
	if strings.Join(names, "|") != want {
		t.Errorf("%q", names)
	}
}

func TestShapeContractFoldsAndProofs(t *testing.T) {
	t.Parallel()

	got := strings.Join(callsEditor(t, utf16Name).folds(libName), "|")
	for _, want := range []string{
		"fold 3-4 comment", "fold 5-7 region", "fold 9-10 ", "fold 32-33 region",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %s", want, got)
		}
	}
}

func TestShapeHolesAreCounted(t *testing.T) {
	t.Parallel()

	for encoding, width := range map[string]int{utf16Name: 2, utf8Name: 4} {
		session := callsEditor(t, encoding)

		var got []lsp.Range

		session.result("rattlery/holes", map[string]any{uriKey: session.uri(libName)}, &got)

		if len(got) != 2 || got[0].Start.Line != 21 {
			t.Fatalf("%v", got)
		}

		last := got[1]
		wide := len(`        unimplemented!("")`) + width

		if last.End.Character != wide {
			t.Errorf("%s: %v, want the end at %d", encoding, last, wide)
		}
	}
}

func TestShapeSelectionGrows(t *testing.T) {
	t.Parallel()

	session := callsEditor(t, utf16Name)

	type step struct {
		Parent *step     `json:"parent"`
		Range  lsp.Range `json:"range"`
	}

	var got []step

	session.result("textDocument/selectionRange", map[string]any{
		textDocument: map[string]any{uriKey: session.uri(libName)},
		"positions":  []lsp.Position{{Line: 9, Character: 9}},
	}, &got)

	var chain []string

	for one := &got[0]; one != nil; one = one.Parent {
		chain = append(
			chain,
			strconv.Itoa(one.Range.Start.Line)+"-"+strconv.Itoa(one.Range.End.Line),
		)
	}

	// The word, the block inside its braces, with them, the whole if, the body, the function, the file.
	if len(chain) < 5 || chain[0] != "9-9" || chain[len(chain)-1] != "0-35" {
		t.Errorf("%v", chain)
	}
}

func TestShapeHintsOnlyWhereTheNameIsNotSaid(t *testing.T) {
	t.Parallel()

	session := callsEditor(t, utf16Name)

	var got []struct {
		Label    string       `json:"label"`
		Position lsp.Position `json:"position"`
	}

	session.result("textDocument/inlayHint", map[string]any{
		textDocument: map[string]any{uriKey: session.uri(libName)},
		"range": lsp.Range{
			Start: lsp.Position{Line: 0, Character: 0},
			End:   lsp.Position{Line: 100, Character: 0},
		},
	}, &got)

	hints := make([]string, 0, len(got))

	for _, one := range got {
		if strings.HasSuffix(one.Label, ":") {
			hints = append(hints, fmt.Sprintf("%d %s", one.Position.Line+1, one.Label))
		}
	}

	if strings.Join(hints, "|") != "28 value:|29 value:|31 by:" {
		t.Errorf("%v", hints)
	}
}

func TestShapeLinksOfCommentsAndImports(t *testing.T) {
	t.Parallel()

	session := callsEditor(t, utf16Name)

	var got []struct {
		Target string    `json:"target"`
		Range  lsp.Range `json:"range"`
	}

	session.of("textDocument/documentLink", libName, &got)

	links := make([]string, 0, len(got))

	for _, one := range got {
		links = append(links, fmt.Sprintf("%d %s", one.Range.Start.Line+1, one.Target))
	}

	all := strings.Join(links, "|")
	for _, want := range []string{"4 " + session.uri("src/other.rt"), "1 " + session.uri("src/other.rt") + "#L1"} {
		if !strings.Contains(all, want) {
			t.Errorf("no %q in %s", want, all)
		}
	}
}

func TestShapeTreeOfModulesAndImports(t *testing.T) {
	t.Parallel()

	session := callsEditor(t, utf16Name)

	var got lsp.Page

	session.result(
		"rattlery/view",
		map[string]any{"id": "modules", uriKey: session.uri(libName)},
		&got,
	)

	if len(got.Nodes) != 2 || got.Nodes[0].Label != libName || !got.Nodes[0].More {
		t.Fatalf("%+v", got.Nodes)
	}

	session.result("rattlery/view", map[string]any{
		"id": "modules", uriKey: session.uri(libName), "node": libName,
	}, &got)

	if len(got.Nodes) != 1 || got.Nodes[0].Label != "super::other::limit" {
		t.Errorf("%+v", got.Nodes)
	}
}

//nolint:paralleltest // it counts the allocations of the whole program, so it runs alone
func TestShapeColoursALongFileInTime(t *testing.T) {
	part := shapeSource(t, "twin.rt")

	var server *lsp.Server

	// The answer to initialize comes after Serve has set the server up, which Colour reads.
	start(t, func(s *lsp.Server) { server = s }).initialize(map[string]any{})

	path := filepath.Join(t.TempDir(), "lib.rt")
	colour := func(lines int) (uint64, uint64) {
		text := strings.Repeat(part, lines/strings.Count(part, "\n")+1)

		var before, after runtime.MemStats

		runtime.ReadMemStats(&before)

		tokens := server.Colour(path, text)

		runtime.ReadMemStats(&after)

		if tokens < lines {
			t.Fatalf("only %d tokens", tokens)
		}

		return after.Mallocs - before.Mallocs, after.TotalAlloc - before.TotalAlloc
	}

	const short, long, slack = 3000, 12000, 5

	fewCount, fewBytes := colour(short)
	manyCount, manyBytes := colour(long)

	t.Logf("%d and %d allocations, %d and %d bytes", fewCount, manyCount, fewBytes, manyBytes)

	if fewCount > 8*short {
		t.Errorf("%d allocations for %d lines", fewCount, short)
	}

	if manyCount > slack*fewCount || manyBytes > slack*fewBytes {
		t.Errorf("four times the lines cost more than %d times as much", slack)
	}
}
