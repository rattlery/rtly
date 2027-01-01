package lsp_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
)

type recordedError string

func (e recordedError) Error() string { return string(e) }

func recordedFormat(t *testing.T, name string) string {
	t.Helper()

	said, err := os.ReadFile(filepath.Join("testdata", "format", name)) //nolint:gosec // a fixture
	if err != nil {
		t.Fatal(err)
	}

	return strings.ReplaceAll(string(said), "\r\n", "\n")
}

// formatOpen opens a .rt file whose text differs from the one on disk for a format request.
func formatOpen(
	t *testing.T, text string, run func(context.Context, string) (string, error),
) *anttWorld {
	t.Helper()

	path := filepath.Join(t.TempDir(), "lib.rt")

	err := os.WriteFile(path, []byte("saved\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	world := &anttWorld{session: nil, server: nil, uri: uriOf(path), starts: atomic.Int32{}}
	world.session = start(t, func(server *lsp.Server) {
		server.ServeFeatures()
		lsp.UseFormatter(server, run)
	})
	world.session.initialize(trusting(utf16Name))
	world.session.notify("textDocument/didOpen", open(world.uri, text))

	return world
}

func askFormat(world *anttWorld) int {
	return world.session.ask("textDocument/formatting", map[string]any{
		textDocument: map[string]any{uriKey: world.uri},
		"options":    map[string]any{},
	})
}

func TestUnsavedTextIsWhatIsFormatted(t *testing.T) {
	t.Parallel()

	world := formatOpen(t, "un  saved\n", func(_ context.Context, text string) (string, error) {
		return strings.ReplaceAll(text, "  ", " "), nil
	})

	wantsText(t, world.result(t, askFormat(world)), `"newText":"un saved\n"`)
}

func TestTheRealSyntaxErrorIsShownAndNothingIsEdited(t *testing.T) {
	t.Parallel()

	said := recordedFormat(t, "broken.err")
	world := formatOpen(t, recordedFormat(t, "broken.rt"),
		func(context.Context, string) (string, error) { return "", recordedError(said) })

	askFormat(world)
	world.told(t, "line 3: syntax error (ExpectedPattern)")
}

func TestTheRealFormatterResultIsOneEditAndACleanFileIsNone(t *testing.T) {
	t.Parallel()

	messy, clean := recordedFormat(t, "messy.rt"), recordedFormat(t, "messy.formatted.rt")
	recorded := func(context.Context, string) (string, error) { return clean, nil }

	edited := formatOpen(t, messy, recorded)
	wantsText(
		t,
		edited.result(t, askFormat(edited)),
		`"newText":"/// The larger`,
		`let open = '{';`,
	)

	untouched := formatOpen(t, clean, recorded)
	if got := untouched.result(t, askFormat(untouched)); got != "[]" {
		t.Error("a clean file is edited:", got)
	}
}
