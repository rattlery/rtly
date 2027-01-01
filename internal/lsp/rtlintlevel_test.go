package lsp_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
)

const levelled = "pub fn flat(x: u64) -> (result: u64)\n    ensures { ⊤ }\n{ x }\n\n" +
	"pub fn later() -> u64 {\n    todo!()\n}\n"

func linted(session *editor) string {
	seen := ""
	for !strings.Contains(seen, "rattlery lint") {
		seen = session.until("textDocument/publishDiagnostics")
	}

	return seen
}

func severityOf(marks, rule string) string {
	for mark := range strings.SplitSeq(marks, `{"code":`) {
		if strings.HasPrefix(mark, `"`+rule+`"`) {
			_, after, _ := strings.Cut(mark, `"severity":`)

			return after[:1]
		}
	}

	return ""
}

func TestARuleOfTheLinterTakesItsLevelFromTheEditorThenRtlyToml(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	toml := "[lint]\nalways_true = \"hint\"\nopen_proof = \"hint\"\nno_result = \"off\"\n"

	err := os.WriteFile(filepath.Join(root, manifestFile), []byte(toml), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	uri := uriOf(filepath.Join(root, "lib.rt"))
	session := start(t, func(server *lsp.Server) { server.ServeFeatures() })
	session.initialize(map[string]any{initOptions: map[string]any{
		"lintRules": map[string]any{"open_proof": "off", "always_true": "loud"},
	}})
	session.notify("textDocument/didOpen", open(uri, levelled))

	marks := linted(session)
	if severityOf(marks, "always_true") != "4" || severityOf(marks, "open_proof") != "" {
		t.Fatal("a hint of rtly.toml and an off of the editor:", marks)
	}

	session.notify("workspace/didChangeConfiguration", map[string]any{
		settingsKey: map[string]any{lsp.SettingsSection: map[string]any{
			"lintRules": map[string]any{"open_proof": "warning"},
		}},
	})
	session.notify("textDocument/didChange", map[string]any{
		textDocument: map[string]any{uriKey: uri, verKey: 2},
		changes:      []any{map[string]any{textField: levelled + "\n"}},
	})

	marks = linted(session)
	if severityOf(marks, "open_proof") != "2" {
		t.Fatal("a warning of the editor over a hint of rtly.toml:", marks)
	}
}
