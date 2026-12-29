package lsp_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
)

func TestPositions(t *testing.T) {
	t.Parallel()

	// é is 2 bytes and 1 UTF-16 unit, the snake is 4 bytes and 2 units.
	doc := lsp.Document{URI: "", Path: "", Text: "a\r\né🐍b\rc\n", Version: 0}

	// byte, line, character in UTF-8, character in UTF-16.
	for _, one := range [][4]int{
		{0, 0, 0, 0},
		{1, 0, 1, 1},
		{3, 1, 0, 0},
		{5, 1, 2, 1},
		{9, 1, 6, 3},
		{10, 1, 7, 4},
		{11, 2, 0, 0},
		{13, 3, 0, 0},
	} {
		offset, line := one[0], one[1]

		for encoding, character := range map[lsp.Encoding]int{lsp.UTF8: one[2], lsp.UTF16: one[3]} {
			want := lsp.Position{Line: line, Character: character}
			if got := doc.Position(offset, encoding); got != want {
				t.Errorf("%s byte %d: %v, want %v", encoding, offset, got, want)
			}

			if got := doc.Offset(want, encoding); got != offset {
				t.Errorf("%s %v: byte %d, want %d", encoding, want, got, offset)
			}
		}
	}

	for position, want := range map[lsp.Position]int{
		{Line: 0, Character: 50}: 1,
		{Line: 1, Character: 2}:  5,
		{Line: 9, Character: 0}:  13,
	} {
		if got := doc.Offset(position, lsp.UTF16); got != want {
			t.Errorf("%v: byte %d, want %d", position, got, want)
		}
	}
}

func TestAWSLShareIsAPath(t *testing.T) {
	t.Parallel()

	want := filepath.FromSlash("//wsl$/Ubuntu/home/a/rtly.toml")

	for _, uri := range []string{
		"file://wsl%24/Ubuntu/home/a/rtly.toml",
		"file://WSL%24/Ubuntu/home/a/rtly.toml",
		"file:////wsl%24/Ubuntu/home/a/rtly.toml",
		"file://wsl$/Ubuntu/home/a/rtly.toml",
	} {
		got, ok := lsp.PathOf(uri)
		if !ok || !strings.EqualFold(got, want) {
			t.Errorf("%s: %q %v", uri, got, ok)
		}
	}
}

func TestPathOf(t *testing.T) {
	t.Parallel()

	for uri, want := range map[string]string{
		"file:///home/a%20b/rtly.toml": "/home/a b/rtly.toml",
		"file:///c%3A/x/rtly.toml":     "c:/x/rtly.toml",
		"file://host/share/rtly.toml":  "//host/share/rtly.toml",
		"untitled:Untitled-1":          "",
	} {
		got, ok := lsp.PathOf(uri)
		if filepath.ToSlash(got) != want || ok != (want != "") {
			t.Errorf("%s: %q %t", uri, got, ok)
		}
	}
}
