package lsp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheRealRattleFmtResultThatChangesACharacterIsRefused(t *testing.T) {
	t.Parallel()

	read := func(name string) string {
		path := filepath.Join("testdata", "format", name)

		text, err := os.ReadFile(path) //nolint:gosec // a fixture
		if err != nil {
			t.Fatal(err)
		}

		return strings.ReplaceAll(string(text), crlf, "\n")
	}
	given, recorded := read("literal.rt"), read("literal.rattle-fmt.out")

	for _, ends := range []string{"\n", crlf} {
		run := sameLiterals(func(context.Context, string) (string, error) {
			return strings.ReplaceAll(recorded, "\n", ends), nil
		})

		out, err := run(t.Context(), strings.ReplaceAll(given, "\n", ends))
		if out != "" || !errors.Is(err, errChangedLiteral) {
			t.Errorf("%q: %q %v", ends, out, err)
		}
	}
}
