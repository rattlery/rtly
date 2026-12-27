package mcp_test

import (
	"context"
	"net/http"
	"net/http/httptest"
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

func TestLargeReadmeIsCut(t *testing.T) {
	t.Parallel()

	long := "# pkg\n\n````text\n" + strings.Repeat("    words and more words\n", 8000) + "````\n"
	srv := sdk.NewServer(&sdk.Implementation{
		Name: hubName, Version: "1", Title: "", Description: "", WebsiteURL: "", Icons: nil,
	}, nil)
	sdk.AddTool(srv, &sdk.Tool{ //nolint:exhaustruct_v5 // only the name matters here
		Name: readmeTool,
	}, func(
		context.Context, *sdk.CallToolRequest, hostedIn,
	) (*sdk.CallToolResult, any, error) {
		return &sdk.CallToolResult{ //nolint:exhaustruct_v5 // only the text matters here
			Content: []sdk.Content{&sdk.TextContent{Text: long, Meta: nil, Annotations: nil}},
		}, nil, nil
	})

	mux := http.NewServeMux()
	mux.Handle("/mcp", sdk.NewStreamableHTTPHandler(
		func(*http.Request) *sdk.Server { return srv }, nil,
	))

	site := httptest.NewServer(mux)
	t.Cleanup(site.Close)

	out, bad := call(t, start(t, newServer(site.URL, nil)), "get_readme",
		map[string]any{nameKey: jsonPkg})
	if bad || len(out) > 49<<10 || !strings.Contains(out, "words\n````\n\nCut here: ") ||
		!strings.Contains(out, "get_contracts with item") {
		t.Errorf("readme = %d bytes, %v", len(out), bad)
	}
}
