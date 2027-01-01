package lsp_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
)

func fixture(t *testing.T, root, name string) string {
	t.Helper()

	text, err := os.ReadFile( //nolint:gosec // a fixture
		filepath.Join(root, filepath.FromSlash(name)),
	)
	if err != nil {
		t.Fatal(err)
	}

	return strings.ReplaceAll(string(text), "\r\n", "\n")
}

func nameAt(t *testing.T, root, name string) string {
	t.Helper()

	text, err := os.ReadFile(filepath.Join(root, "src", "lib.rt")) //nolint:gosec // a fixture
	if err != nil {
		t.Fatal(err)
	}

	return strconv.Itoa(bytes.Index(text, []byte("fn "+name)) + len("fn "))
}

func ruleHovers(
	t *testing.T, answer func(string, any) string, text, hover string,
	point func(line, char int) map[string]any,
) {
	t.Helper()
	inOrder(t, hover, "The rules as written", "Before the call, this must be true", "After it, ")

	if got := answer(hoverMethod, point(2, 6)); !strings.Contains(got, "caller must") {
		t.Error("keyword:", got)
	}

	for _, one := range []struct{ word, said string }{
		{"requires", "the caller must make this true"},
		{"ensures", "states that this holds when it returns"},
	} {
		before, _, found := strings.Cut(text, "    "+one.word)
		if !found {
			t.Fatal("not in the fixture:", one.word)
		}

		got := answer(hoverMethod, point(strings.Count(before, "\n"), len("    ")))
		if !strings.Contains(got, one.said) || strings.Contains(got, "proved") {
			t.Error("rule:", got)
		}
	}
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

	point := func(line, char int) map[string]any {
		return map[string]any{
			textDocument: map[string]any{uriKey: uri},
			position:     map[string]any{lineKey: line, charKey: char},
		}
	}

	whole := point(0, 0)
	whole["range"] = map[string]any{
		startKey: map[string]any{lineKey: 0, charKey: 0},
		endKey:   map[string]any{lineKey: 40, charKey: 0},
	}

	var hover string
	for !strings.Contains(hover, "contract stated, not looked up here") {
		hover = session.answer(hoverMethod, point(11, 4))
	}

	inOrder(t, hover, "fn up", "requires", "ensures", "Gives a bigger number")

	ruleHovers(t, session.answer, fixture(t, root, "src/lib.rt"), hover, point)

	hints := session.answer("textDocument/inlayHint", whole)
	if strings.Count(hints, "stated · requires") != 2 {
		t.Error("hints:", hints)
	}

	actions := session.answer("textDocument/codeAction", point(26, 4))
	inOrder(t, actions, "requires { ⊤ }", "ensures { ⊤ }")

	checkContractsView(t, session, root, uri)

	checkConditionsToggle(t, session, whole)
}

func checkContractsView(t *testing.T, session *editor, root, uri string) {
	t.Helper()

	view := map[string]any{"id": contractsView, uriKey: uri}
	list := session.answer(viewMethod, view)
	inOrder(t, list, `"up"`, `"twice"`, "With a contract", `"later"`, "Without a contract")

	view["node"] = "fn:src/lib.rt:" + nameAt(t, root, "twice")
	inOrder(t, session.answer(viewMethod, view), "Nothing unproved")

	view["node"] = "fn:src/lib.rt:" + nameAt(t, root, "flat")
	inOrder(t, session.answer(viewMethod, view), "unsafe code")
}

func checkConditionsToggle(t *testing.T, session *editor, whole map[string]any) {
	t.Helper()

	session.answer("workspace/executeCommand", map[string]any{
		commandField: "rattlery.server.conditions",
	})

	hints := session.answer("textDocument/inlayHint", whole)
	if strings.Contains(hints, "stated · ") || !strings.Contains(hints, "stated") {
		t.Error("conditions are still shown:", hints)
	}
}
