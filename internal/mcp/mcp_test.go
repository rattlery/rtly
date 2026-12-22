package mcp_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rattlery/rtly/internal/mcp"
)

const (
	nameKey    = "name"
	jsonPkg    = "acme/json"
	v100       = "1.0.0"
	versionKey = "version"
)

var errBoom = errors.New("boom")

type fakeBackend struct {
	err      error
	added    string
	verified string
}

func (f *fakeBackend) Add(_ context.Context, hub, dir, spec string) error {
	f.added = hub + "|" + dir + "|" + spec

	return f.err
}

func (f *fakeBackend) VerifyAll(_ context.Context, hub, dir string) error {
	f.verified = hub + "|" + dir

	return f.err
}

func (*fakeBackend) Doctor(_ context.Context, w io.Writer) int {
	write(w, "rtly ok\n")

	return 0
}

func start(t *testing.T, srv *mcp.Server) *sdk.ClientSession {
	t.Helper()

	ctx := t.Context()
	serverT, clientT := sdk.NewInMemoryTransports()

	session, err := srv.New().Connect(ctx, serverT, nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = session.Close() }) //nolint:errcheck // test teardown

	info := &sdk.Implementation{
		Name:        "test",
		Version:     "1",
		Title:       "",
		Description: "",
		WebsiteURL:  "",
		Icons:       nil,
	}

	client, err := sdk.NewClient(info, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = client.Close() }) //nolint:errcheck // test teardown

	return client
}

func call(
	t *testing.T,
	session *sdk.ClientSession,
	name string,
	args map[string]any,
) (string, bool) {
	t.Helper()

	params := &sdk.CallToolParams{
		Meta:           nil,
		Name:           name,
		Arguments:      args,
		InputResponses: nil,
		RequestState:   "",
	}

	res, err := session.CallTool(t.Context(), params)
	if err != nil {
		t.Fatal(err)
	}

	var out strings.Builder

	for _, content := range res.Content {
		if tc, ok := content.(*sdk.TextContent); ok {
			out.WriteString(tc.Text) //nolint:revive // Builder never fails
		}
	}

	return out.String(), res.IsError
}

func write(w io.Writer, s string) {
	_, _ = io.WriteString(w, s) //nolint:errcheck // test hub
}

func hubServer(t *testing.T) *httptest.Server {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("/v0/search", func(w http.ResponseWriter, r *http.Request) {
		write(w, `{"q":"`+r.URL.Query().Get("q")+`","proved":"`+r.URL.Query().Get("proved")+`"}`)
	})
	mux.HandleFunc("/v0/packages/acme/json", func(w http.ResponseWriter, _ *http.Request) {
		write(
			w,
			`{"name":"json","versions":[{"version":"1.0.0","tier":"proved","claims":{"holes":0}}]}`,
		)
	})
	mux.HandleFunc("/v0/packages/acme/json/1.0.0", func(w http.ResponseWriter, _ *http.Request) {
		write(w, `{"version":"1.0.0","claims":{"axioms":0}}`)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return srv
}

func newServer(hub string, backend mcp.Backend) *mcp.Server {
	return &mcp.Server{Backend: backend, Hub: hub, Version: ""}
}

func TestListTools(t *testing.T) {
	t.Parallel()

	session := start(t, newServer("http://127.0.0.1:1", nil))

	tools, err := session.ListTools(t.Context(), nil)
	if err != nil || len(tools.Tools) != 5 {
		t.Fatalf("tools = %v, err %v", tools, err)
	}
}

func TestSearch(t *testing.T) {
	t.Parallel()

	session := start(t, newServer(hubServer(t).URL, nil))

	out, bad := call(t, session, "search", map[string]any{"query": "json", "proved": true})
	if bad || !strings.Contains(out, `"proved":"1"`) || !strings.Contains(out, `"q":"json"`) {
		t.Errorf("search = %q", out)
	}
}

func TestInspect(t *testing.T) {
	t.Parallel()

	session := start(t, newServer(hubServer(t).URL, nil))

	out, bad := call(t, session, "inspect", map[string]any{nameKey: jsonPkg})
	if bad || !strings.Contains(out, "claims_as_claimed_by_publisher") ||
		strings.Contains(out, `"claims"`) {
		t.Errorf("inspect = %q", out)
	}

	out, bad = call(t, session, "inspect", map[string]any{nameKey: jsonPkg, versionKey: v100})
	if bad || !strings.Contains(out, "as_claimed") {
		t.Errorf("inspect version = %q", out)
	}

	_, bad = call(t, session, "inspect", map[string]any{nameKey: "acme/missing"})
	if !bad {
		t.Error("missing package should be an error result")
	}

	_, bad = call(t, session, "inspect", map[string]any{nameKey: "../etc"})
	if !bad {
		t.Error("bad name should be refused")
	}
}

func TestInspectCountsLargeClaimsPerLibrary(t *testing.T) {
	t.Parallel()

	props := make([]string, 0, 10000)
	results := make([]string, 0, 10000)

	for idx := range 10000 {
		name := fmt.Sprintf("p%d", idx)
		props = append(props, fmt.Sprintf(
			`{"name":%q,"status":"proved","covers":"lib%d::m::f","statement":%q}`,
			name, idx%2, strings.Repeat("x", 600),
		))
		results = append(results, fmt.Sprintf(`{"name":%q,"proved":true}`, name))
	}

	reply := `{"claims":{"properties":[` + strings.Join(props, ",") +
		`]},"recheck":{"properties":[` + strings.Join(results, ",") + `]}}`

	session := inspecting(t, reply)
	args := map[string]any{nameKey: jsonPkg, versionKey: v100}

	out, bad := call(t, session, "inspect", args)
	if bad || len(out) > 4<<10 || !strings.Contains(out, `"lib1":5000`) ||
		strings.Contains(out, `"properties"`) {
		t.Errorf("summary = %d bytes, %v", len(out), bad)
	}

	args["library"] = "lib1"
	checkOneLibrary(t, session, args)
}

func checkOneLibrary(t *testing.T, session *sdk.ClientSession, args map[string]any) {
	t.Helper()

	out, bad := call(t, session, "inspect", args)

	if bad || len(out) > 256<<10 || strings.Count(out, `"statement"`) != 200 ||
		strings.Count(out, `"proved":true`) != 200 || strings.Contains(out, "lib0::") ||
		!strings.Contains(out, `"pages":25`) {
		t.Errorf("library = %d bytes, %v", len(out), bad)
	}

	args["page"] = 25

	out, bad = call(t, session, "inspect", args)
	if bad || strings.Count(out, `"statement"`) != 200 || !strings.Contains(out, `"p9999"`) {
		t.Errorf("last page = %d bytes, %v", len(out), bad)
	}
}

func inspecting(t *testing.T, reply string) *sdk.ClientSession {
	t.Helper()

	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		write(w, reply)
	}))
	t.Cleanup(hub.Close)

	return start(t, newServer(hub.URL, nil))
}

func TestInspectKeepsSmallClaims(t *testing.T) {
	t.Parallel()

	session := inspecting(t, `{"claims":{"properties":[{"name":"safe","covers":"json"}]}}`)
	args := map[string]any{nameKey: jsonPkg, versionKey: v100}

	out, bad := call(t, session, "inspect", args)
	if bad || !strings.Contains(out, `"safe"`) || strings.Contains(out, "per_library") {
		t.Errorf("inspect = %q", out)
	}
}

func TestInspectDoesNotIndentDeepReplies(t *testing.T) {
	t.Parallel()

	const depth = 9000

	session := inspecting(t, `{"claims":`+strings.Repeat("[", depth)+strings.Repeat("]", depth)+"}")

	out, bad := call(t, session, "inspect", map[string]any{nameKey: jsonPkg, versionKey: v100})
	if bad || len(out) > 3*depth {
		t.Errorf("inspect = %d bytes, %v", len(out), bad)
	}
}

func TestInspectListsPropertiesThatCoverNothing(t *testing.T) {
	t.Parallel()

	props := strings.Repeat(`{"name":"bare"},`, 200) + `{"name":"last","covers":""}`
	session := inspecting(t, `{"claims":{"properties":[`+props+`]}}`)
	args := map[string]any{nameKey: jsonPkg, versionKey: v100}

	out, bad := call(t, session, "inspect", args)
	if bad || !strings.Contains(out, `"(none)":201`) {
		t.Errorf("summary = %q", out)
	}

	args["library"], args["page"] = "(none)", 2

	out, bad = call(t, session, "inspect", args)
	if bad || !strings.Contains(out, `"last"`) {
		t.Errorf("library = %q", out)
	}
}

func TestInspectSaysAReplyIsTooLarge(t *testing.T) {
	t.Parallel()

	session := inspecting(t, `{"name":"`+strings.Repeat("x", 16<<20)+`"}`)

	out, bad := call(t, session, "inspect", map[string]any{nameKey: jsonPkg})
	if !bad || !strings.Contains(out, "too large") || !strings.Contains(out, "pass version") {
		t.Errorf("inspect = %.200q", out)
	}
}

func TestBackendTools(t *testing.T) {
	t.Parallel()

	hub := hubServer(t)
	backend := &fakeBackend{err: nil, added: "", verified: ""}
	session := start(t, newServer(hub.URL, backend))

	_, bad := call(t, session, "add", map[string]any{"spec": "acme/json@1.0.0", "dir": "p"})
	if bad || backend.added != hub.URL+"|p|acme/json@1.0.0" {
		t.Errorf("add recorded %q", backend.added)
	}

	_, bad = call(t, session, "verify", nil)
	if bad || backend.verified != hub.URL+"|." {
		t.Errorf("verify recorded %q", backend.verified)
	}

	out, bad := call(t, session, "doctor", nil)
	if bad || !strings.Contains(out, "rtly ok") {
		t.Errorf("doctor = %q", out)
	}
}

func TestBackendError(t *testing.T) {
	t.Parallel()

	session := start(
		t,
		newServer("http://127.0.0.1:1", &fakeBackend{err: errBoom, added: "", verified: ""}),
	)

	out, bad := call(t, session, "add", map[string]any{"spec": "a/b"})
	if !bad || !strings.Contains(out, "boom") {
		t.Errorf("add = %q, %v", out, bad)
	}
}

func TestNoBackend(t *testing.T) {
	t.Parallel()

	session := start(t, newServer("http://127.0.0.1:1", nil))

	_, bad := call(t, session, "verify", nil)
	if !bad {
		t.Error("verify without backend should be an error result")
	}
}
