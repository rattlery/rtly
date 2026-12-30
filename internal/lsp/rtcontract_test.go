package lsp_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
)

func fixture(t *testing.T, root, name string) string {
	t.Helper()

	text, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}

	return strings.ReplaceAll(string(text), "\r\n", "\n")
}

func nameAt(t *testing.T, root, name string) string {
	t.Helper()

	text, err := os.ReadFile(filepath.Join(root, "src", "lib.rt"))
	if err != nil {
		t.Fatal(err)
	}

	return strconv.Itoa(strings.Index(string(text), "fn "+name) + len("fn "))
}

func TestContractsAreShownAndChecked(t *testing.T) {
	t.Parallel()

	root, err := filepath.Abs(filepath.Join("testdata", "contracts"))
	if err != nil {
		t.Fatal(err)
	}

	session := start(t, func(server *lsp.Server) { server.ServeFeatures() })
	session.initialize(map[string]any{})

	uri := uriOf(filepath.Join(root, "src", "lib.rt"))
	session.notify("textDocument/didOpen", open(uri, fixture(t, root, "src/lib.rt")))

	var marks string
	for !strings.Contains(marks, "rattlery lint") {
		marks = session.until("textDocument/publishDiagnostics")
	}

	inOrder(t, marks, "always_true", "open_proof")

	if strings.Count(marks, "always_true") != 1 || strings.Contains(marks, "unsafe_code") {
		t.Error("an allowed line or a rule that is off still warns:", marks)
	}

	at := func(line, char int) map[string]any {
		return map[string]any{
			textDocument: map[string]any{uriKey: uri},
			position:     map[string]any{lineKey: line, charKey: char},
		}
	}

	whole := at(0, 0)
	whole["range"] = map[string]any{
		"start": map[string]any{lineKey: 0, charKey: 0},
		"end":   map[string]any{lineKey: 40, charKey: 0},
	}

	var hover string
	for !strings.Contains(hover, "Contract: stated") {
		hover = session.answer(hoverMethod, at(11, 4))
	}

	inOrder(t, hover, "fn up", "requires", "ensures", "Gives a bigger number")

	if got := session.answer(hoverMethod, at(2, 6)); !strings.Contains(got, "caller must") {
		t.Error("keyword:", got)
	}

	hints := session.answer("textDocument/inlayHint", whole)
	if strings.Count(hints, "stated · requires") != 2 {
		t.Error("hints:", hints)
	}

	actions := session.answer("textDocument/codeAction", at(26, 4))
	inOrder(t, actions, "requires { ⊤ }", "ensures { ⊤ }")

	view := map[string]any{"id": "contracts", "uri": uri}
	list := session.answer(viewMethod, view)
	inOrder(t, list, `"up"`, `"twice"`, "With a contract", `"later"`, "Without a contract")

	view["node"] = "fn:src/lib.rt:" + nameAt(t, root, "twice")
	inOrder(t, session.answer(viewMethod, view), "Nothing unproved")

	view["node"] = "fn:src/lib.rt:" + nameAt(t, root, "flat")
	inOrder(t, session.answer(viewMethod, view), "unsafe code")

	session.answer("workspace/executeCommand", map[string]any{
		commandField: "rattlery.server.conditions",
	})

	hints = session.answer("textDocument/inlayHint", whole)
	if strings.Contains(hints, "stated · ") || !strings.Contains(hints, "stated") {
		t.Error("conditions are still shown:", hints)
	}
}
