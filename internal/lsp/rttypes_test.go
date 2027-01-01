package lsp_test

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
)

// openTypes opens the fixture in a server with every feature.
//
//nolint:gocritic,revive // the session, the address and the text of the fixture
func openTypes(t *testing.T) (*editor, string, string) {
	t.Helper()

	root, err := filepath.Abs(filepath.Join("testdata", "types"))
	if err != nil {
		t.Fatal(err)
	}

	session := start(t, func(server *lsp.Server) { server.ServeFeatures() })
	session.initialize(map[string]any{})

	uri := uriOf(filepath.Join(root, "src", "lib.rt"))
	text := fixture(t, root, "src/lib.rt")
	session.notify("textDocument/didOpen", open(uri, text))

	return session, uri, text
}

// spot is the line and the character of the first letter behind before in the text.
//
//nolint:gocritic,revive // a line and a character
func spot(t *testing.T, text, before, behind string) (int, int) {
	t.Helper()

	start := strings.Index(text, before+behind)
	if start < 0 {
		t.Fatalf("no %q", before+behind)
	}

	upTo := text[:start+len(before)]

	return strings.Count(upTo, "\n"), len(upTo) - strings.LastIndex(upTo, "\n") - 1
}

const (
	seenPoint = "p: Point"
	seenU32   = "u32"
)

type typeHover struct {
	Contents typeHoverText `json:"contents"`
}

type typeHoverText struct {
	Value string `json:"value"`
}

type expected struct{ before, behind, want string }

func typesHovered() []expected {
	return []expected{
		{before: "fn values(", behind: "p: Point", want: seenPoint},
		{before: "let ", behind: "a = p.x", want: "a: u32"},
		{before: "let a = ", behind: "p.x", want: seenPoint},
		{before: "let a = p.", behind: "x;", want: seenU32},
		{before: "let c = Holder::", behind: "new", want: "Holder<u32>"},
		{before: "c = Holder::new(p.", behind: "sum", want: seenU32},
		{before: "sum(", behind: "LIMIT", want: seenU32},
		{before: "let d = c.", behind: "get", want: "&u32"},
		{before: "let f = ", behind: "Holder {", want: "Holder<Pair>"},
		{before: "held: ", behind: "Pair(1", want: "Pair"},
		{before: "let i = ", behind: "\"text\"", want: "&str"},
		{before: "let h = ", behind: "7u64", want: "u64"},
		{before: "if let Some(", behind: "found", want: "found: Point"},
		{before: "let line = ", behind: "first", want: "first: &u16"},
		{before: "for &", behind: "byte", want: "byte: u8"},
		{before: "self.", behind: "held\n    }", want: "T"},
		{before: "fn sum(&", behind: "self", want: "self: &Point"},
	}
}

func TestHoverShowsTheType(t *testing.T) {
	t.Parallel()

	session, uri, text := openTypes(t)
	shown := regexp.MustCompile("```rattle\n(.*)\n```")
	hover := func(before, behind string) []string {
		line, char := spot(t, text, before, behind)

		var out []string

		var answer typeHover

		err := json.Unmarshal([]byte(session.answer(hoverMethod, at(uri, line, char))), &answer)
		if err != nil {
			t.Fatal(err)
		}

		for _, one := range shown.FindAllStringSubmatch(answer.Contents.Value, -1) {
			// The signature of a function is the contract's hover, not a type.
			if !strings.HasPrefix(one[1], "fn ") {
				out = append(out, one[1])
			}
		}

		return out
	}

	for _, one := range typesHovered() {
		if got := hover(one.before, one.behind); !slices.Contains(got, one.want) {
			t.Errorf("%s|%s: want %q, got %q", one.before, one.behind, one.want, got)
		}
	}

	for _, one := range []struct{ before, behind string }{
		{before: "let ", behind: "n1 ="},
		{before: "let n1 = ", behind: "1;"},
		{before: "let n3 = p.", behind: "missing"},
		{before: "let n4 = ", behind: "unknown"},
		{before: "let n5 = ", behind: "same"},
		{before: "// Nothing ", behind: "below"},
		{before: "", behind: "struct Point"},
	} {
		if got := hover(one.before, one.behind); len(got) != 0 {
			t.Errorf("%s|%s: want no type, got %q", one.before, one.behind, got)
		}
	}
}
