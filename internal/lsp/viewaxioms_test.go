package lsp_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
)

const contractsView = "contracts"

func TestTheContractsViewListsAxiomsOfModBlocks(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	lib := "fn one() -> u32\n    ensures { result == 1 }\n{\n    1\n}\n"

	for name, text := range map[string]string{
		"rtly.toml":    "[package]\nname = \"github.com/acme/axioms\"\nversion = \"1.0.0\"\n",
		libName:        lib,
		"specs/a.antt": "mod M where\n  axiom inside : Nat\n  axiom pub ◌+◌ : Nat\n",
	} {
		full := filepath.Join(root, filepath.FromSlash(name))
		must(t, os.MkdirAll(filepath.Dir(full), 0o750))
		must(t, os.WriteFile(full, []byte(text), 0o600))
	}

	session := start(t, func(server *lsp.Server) { server.ServeFeatures() })
	session.initialize(map[string]any{})

	uri := uriOf(filepath.Join(root, "src", "lib.rt"))
	session.notify("textDocument/didOpen", open(uri, lib))

	node := "fn:src/lib.rt:" + strconv.Itoa(strings.Index(lib, "one"))
	got := session.answer(
		viewMethod,
		map[string]any{"id": contractsView, uriKey: uri, nodeKey: node},
	)

	for _, want := range []string{"inside: axiom", "◌+◌: axiom"} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in %s", want, got)
		}
	}
}
