package lsp

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const heldSource = "pub fn one() -> u32\n    ensures { result == 1 }\n{\n    1\n}\n"

type reviewedProject struct {
	found           *recorder
	out             *bytes.Buffer
	root, uri, file string
}

func reviewedOf(t *testing.T) *reviewedProject {
	t.Helper()
	t.Setenv("RTLY_CACHE", t.TempDir())

	root := t.TempDir()
	file := filepath.Join(root, "lib.rt")

	err := os.WriteFile(file, []byte(heldSource), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	server := New(
		"dev",
		Child{Program: "", env: nil, leave: nil, grace: 0},
		func(string) string { return root },
	)
	out := &bytes.Buffer{}
	server.out = out
	registerRecord(server)

	return &reviewedProject{
		found: server.keeps, root: root, uri: fileURI(file), file: file, out: out,
	}
}

func commandFor(t *testing.T, args *projectArgs) json.RawMessage {
	t.Helper()

	raw, err := json.Marshal(map[string]any{"arguments": []*projectArgs{args}})
	if err != nil {
		t.Fatal(err)
	}

	return raw
}

func (p *reviewedProject) run(t *testing.T, handler Handler, name string) {
	t.Helper()

	_, err := handler(t.Context(), commandFor(t, about(p.uri, name)))
	if err != nil {
		t.Fatal(err)
	}

	p.found.server.flush()
}

func (p *reviewedProject) write(t *testing.T, text string) {
	t.Helper()

	err := os.WriteFile(p.file, []byte(text), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	p.found.listen(methodWatched, p.file)
	p.found.server.flush()
}

//nolint:paralleltest // t.Setenv
func TestTheViewNamesWhatChangedSinceTheReviewedState(t *testing.T) {
	project := reviewedOf(t)

	wants(t, recordPage(t, project.found, project.uri), "Reviewed state | none accepted yet")

	project.run(t, project.found.accept, "")
	project.write(t, strings.ReplaceAll(heldSource, "    ", "  "))
	wants(t, recordPage(t, project.found, project.uri), "no contract, axiom or hole changed")

	project.write(t, strings.Replace(heldSource, "== 1", ">= 1", 1))
	wants(t, recordPage(t, project.found, project.uri),
		"1 change since", "lib.rt::one ensures #1: statement changed, check it is not weaker",
		"was result == 1, now result >= 1")
}

//nolint:paralleltest // t.Setenv
func TestAProtectedFileWarnsWhenItChangesAndIsStillWritten(t *testing.T) {
	project := reviewedOf(t)
	project.run(t, project.found.protect, "lib.rt")

	if strings.Contains(project.out.String(), protectedChanged) {
		t.Fatal("warned with nothing changed")
	}

	wants(t, recordPage(t, project.found, project.uri), "lib.rt | unchanged")

	project.write(t, heldSource+"// more\n")
	project.write(t, heldSource+"// and more\n")
	wants(t, recordPage(t, project.found, project.uri), "lib.rt | changed")

	said := project.out.String()
	if strings.Count(said, "window/showMessage") != 1 ||
		!strings.Contains(said, "publishDiagnostics") {
		t.Error("one message and a warning on the file:", said)
	}

	project.out.Reset()
	project.write(t, heldSource)

	if got := project.out.String(); !strings.Contains(got, `"diagnostics":[]`) {
		t.Error("the warning stays:", got)
	}

	project.run(t, project.found.unprotect, "lib.rt")
	project.out.Reset()
	project.write(t, "// other\n")

	if strings.Contains(project.out.String(), protectedChanged) {
		t.Error("warned after protection ended")
	}
}
