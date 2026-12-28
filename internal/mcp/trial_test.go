package mcp_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type canned struct {
	out  string
	code int
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (s canned) Run(context.Context, string, []string) (string, int) { return s.out, s.code }

func answering(t *testing.T, out string, code int) *sdk.ClientSession {
	t.Helper()

	return start(t, newServer("http://127.0.0.1:1", canned{out: out, code: code}))
}

func TestNullArgumentIsLeftOut(t *testing.T) {
	t.Parallel()

	backend := &fakeBackend{ran: nil, code: 0}
	session := start(t, newServer("http://127.0.0.1:1", backend))

	out, bad := call(t, session, "list_dependencies", map[string]any{dirKey: nil, nameKey: nil})
	if bad || len(backend.ran) != 1 || backend.ran[0] != ".|list" {
		t.Errorf("list = %q, ran %v", out, backend.ran)
	}
}

func TestBadDirSaysWhatToGive(t *testing.T) {
	t.Parallel()

	session := answering(t, "chdir: not found", 2)
	dir := filepath.Join(t.TempDir(), strings.Repeat("x", 5000))

	for _, tool := range []string{"list_dependencies", "prove_package", "publish_package"} {
		out, bad := call(t, session, tool, map[string]any{dirKey: dir})
		if !bad || !strings.Contains(out, "leave dir out") || len(out) > 600 {
			t.Errorf("%s = %v %q", tool, bad, out)
		}
	}
}

func TestLongQuerySaysWhatToGive(t *testing.T) {
	t.Parallel()

	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusRequestURITooLong)
	}))
	t.Cleanup(hub.Close)

	out, bad := call(t, start(t, newServer(hub.URL, nil)), "search_packages",
		map[string]any{queryKey: jsonWord})
	if !bad || !strings.Contains(out, "a few task words in query") {
		t.Errorf("search = %q", out)
	}
}

func TestHintsNameTools(t *testing.T) {
	t.Parallel()

	session := answering(t, "github.com/a/b.c 2.0.0 is outside the range ^1.0.0: "+
		"rtly update --latest github.com/a/b.c takes it.\n"+
		"rtly update github.com/a/b takes its Latest. run rtly fetch. rtly update takes it.\n", 0)

	out, _ := call(t, session, "update_dependencies", nil)
	want := "github.com/a/b.c 2.0.0 is outside the range ^1.0.0: " +
		`add_dependencies with names ["github.com/a/b.c@version"] takes it.` + "\n" +
		`update_dependencies with names ["github.com/a/b"] takes its Latest. ` +
		"run sync_dependencies. update_dependencies takes it.\n"

	if out != want {
		t.Errorf("update = %q", out)
	}

	out, bad := call(t, session, "compare_versions", map[string]any{
		nameKey: jsonPkg + "@" + v100, fromKey: v100, "to": "2.0.0",
	})
	if !bad || !strings.Contains(out, `give name as "`+jsonPkg+`"`) {
		t.Errorf("compare = %q", out)
	}
}

func TestHintsAreRunnable(t *testing.T) {
	t.Parallel()

	for said, want := range map[string]string{
		"rtly update --latest github.com/a/b@1.2.0 takes it.": `add_dependencies with names ` +
			`["github.com/a/b@1.2.0"] takes it.`,
		"rtly update --latest takes Latest.": `add_dependencies with names ` +
			`["github.com/owner/name@version"] takes Latest.`,
		"rtly update --latest gitlab.com/a/b/c takes it.": `add_dependencies with names ` +
			`["gitlab.com/a/b/c@version"] takes it.`,
		"rtly add --dev github.com/a/b --to //:t": "rtly add --dev github.com/a/b --to //:t",
		"rtly add github.com/a/b --to //:t":       "rtly add github.com/a/b --to //:t",
	} {
		out, _ := call(t, answering(t, said+"\n", 0), "update_dependencies", nil)
		if out != want+"\n" {
			t.Errorf("%q = %q", said, out)
		}
	}
}

func TestAFileAsDirIsNotCalledMissing(t *testing.T) {
	t.Parallel()

	file := filepath.Join(t.TempDir(), "file")

	err := os.WriteFile(file, nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	out, bad := call(t, answering(t, "chdir: not a directory", 2), "list_dependencies",
		map[string]any{dirKey: file})
	if !bad || !strings.Contains(out, "not a folder") || strings.Contains(out, "no such folder") {
		t.Errorf("list = %v %q", bad, out)
	}
}

func TestUnknownLibraryListsTheKnownOnes(t *testing.T) {
	t.Parallel()

	session := inspecting(t, `{"claims":{"properties":[{"name":"a","covers":"json::a"}]}}`)
	args := map[string]any{nameKey: jsonPkg, versionKey: v100, "library": "yaml"}

	out, bad := call(t, session, "get_package", args)
	if bad || !strings.Contains(out, "Pass library as one of: json.") {
		t.Errorf("unknown library = %q", out)
	}

	args["library"] = jsonWord

	out, bad = call(t, session, "get_package", args)
	if bad || strings.Contains(out, "note") {
		t.Errorf("known library = %q", out)
	}
}

func TestListWithoutALockSaysNoPackages(t *testing.T) {
	t.Parallel()

	session := answering(t, "Warning: no rtly.lock in /p.\n", 0)

	out, bad := call(t, session, "list_dependencies", nil)
	if bad || !strings.Contains(out, "No packages in rtly.lock") {
		t.Errorf("list = %q", out)
	}
}
