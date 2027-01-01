package lsp_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
)

// standInFormatter takes the second of two spaces out: of standard input as cargo, else of the
// file it is given as the bare formatter.
func standInFormatter(args []string) {
	tidy := func(text []byte) string { return strings.ReplaceAll(string(text), "  ", " ") }

	if args[0] == "rattle" {
		text, err := io.ReadAll(os.Stdin)
		if err == nil {
			_, err = fmt.Fprint(os.Stdout, tidy(text))
		}

		if err != nil {
			os.Exit(1) //nolint:revive // stands in for a program
		}

		return
	}

	text, err := os.ReadFile(args[0]) //nolint:gosec // the test's own
	if err == nil {
		err = os.WriteFile(args[0], []byte(tidy(text)), 0o600) //nolint:gosec // the same
	}

	if err != nil {
		os.Exit(1) //nolint:revive // stands in for a program
	}
}

func formatAsked(t *testing.T, options map[string]any) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "lib.rt")

	err := os.WriteFile(path, []byte("a  b\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	world := &anttWorld{session: nil, server: nil, uri: uriOf(path), starts: atomic.Int32{}}
	world.session = start(t, func(server *lsp.Server) {
		server.ServeFeatures()
		lsp.UseFormatter(server, func(_ context.Context, text string) (string, error) {
			return strings.ReplaceAll(text, "  ", " "), nil
		})
	})
	world.session.initialize(options)
	world.session.notify("textDocument/didOpen", open(world.uri, "a  b\n"))

	return world.ask(t, "textDocument/formatting", 0, 0)
}

func TestFormattingARTFileIsOneEdit(t *testing.T) {
	t.Parallel()

	wantsText(
		t,
		formatAsked(t, trusting(utf16Name)),
		`"newText":"a b\n"`,
		`"end":{"character":0,"line":1}`,
	)
}

func TestNoFormatterRunsInAFolderThatIsNotTrusted(t *testing.T) {
	t.Parallel()

	if got := formatAsked(t, map[string]any{}); got != "null" {
		t.Error(got)
	}
}
