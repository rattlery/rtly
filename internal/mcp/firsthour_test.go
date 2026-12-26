package mcp_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestContractsAcceptALibraryName(t *testing.T) {
	t.Parallel()

	srv := sdk.NewServer(&sdk.Implementation{
		Name: hubName, Version: "1", Title: "", Description: "", WebsiteURL: "", Icons: nil,
	}, nil)
	sdk.AddTool(srv, &sdk.Tool{ //nolint:exhaustruct_v5 // only the name matters here
		Name: contracts,
	}, func(
		_ context.Context, _ *sdk.CallToolRequest, in hostedIn,
	) (*sdk.CallToolResult, any, error) {
		text := "Nothing is named that."
		if in.Item == "" || in.Item == "depth_ok" {
			text = "found " + in.Item
		}

		return &sdk.CallToolResult{ //nolint:exhaustruct_v5 // only the text matters here
			Content: []sdk.Content{&sdk.TextContent{Text: text, Meta: nil, Annotations: nil}},
		}, nil, nil
	})

	mux := http.NewServeMux()
	mux.Handle("/mcp", sdk.NewStreamableHTTPHandler(
		func(*http.Request) *sdk.Server { return srv }, nil,
	))
	mux.HandleFunc("/v0/packages/", func(w http.ResponseWriter, _ *http.Request) {
		write(w, `{"versions":[{"version":"1.0.0","libraries":[{"name":"json"}]}]}`)
	})

	site := httptest.NewServer(mux)
	t.Cleanup(site.Close)

	session := start(t, newServer(site.URL, nil))

	for item, want := range map[string]string{
		"json::depth_ok": "found depth_ok",
		jsonWord:         "found ",
		"other::depth":   "Nothing is named that.",
	} {
		out, bad := call(t, session, contracts, map[string]any{nameKey: jsonPkg, "item": item})
		if bad || out != want {
			t.Errorf("%s = %v %q", item, bad, out)
		}
	}
}

func TestSchemasRequireAndOldNamesAreUnlisted(t *testing.T) {
	t.Parallel()

	backend := &fakeBackend{ran: nil, code: 0}
	session := start(t, newServer("http://127.0.0.1:1", backend))

	tools, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	required := map[string]string{
		"get_package": nameKey, "get_contracts": nameKey, "get_readme": nameKey,
		"compare_versions": nameKey, "remove_dependencies": namesKey, "add_dependencies": namesKey,
	}

	for _, tool := range tools.Tools {
		schema, ok := tool.InputSchema.(map[string]any)
		if !ok {
			t.Fatal(tool.Name)
		}

		props := asMap(schema["properties"])
		if _, old := props["spec"]; old || tool.Name == "inspect" {
			t.Error("an old name is listed", tool.Name)
		}

		want, found := required[tool.Name]
		got := asList(schema["required"])

		if found && !slices.Contains(got, any(want)) {
			t.Errorf("%s requires %v", tool.Name, got)
		}
	}
}

func TestOldNamesAndEmptyArguments(t *testing.T) {
	t.Parallel()

	backend := &fakeBackend{ran: nil, code: 0}
	session := start(t, newServer("http://127.0.0.1:1", backend))

	out, bad := call(t, session, addName, map[string]any{namesKey: []string{"a/b", "c/d"}})
	if bad || backend.ran[0] != ".|add a/b c/d" {
		t.Error(out, backend.ran)
	}

	out, bad = call(t, session, addName, map[string]any{namesKey: []string{}})
	if !bad || !strings.Contains(out, `"names"`) {
		t.Error(out)
	}

	out, bad = call(t, session, "why", map[string]any{nameKey: ""})
	if !bad || !strings.Contains(out, `"name"`) {
		t.Error(out)
	}
}

func TestReadmeShowsTheEnforcedTier(t *testing.T) {
	t.Parallel()

	srv := sdk.NewServer(&sdk.Implementation{
		Name: hubName, Version: "1", Title: "", Description: "", WebsiteURL: "", Icons: nil,
	}, nil)
	sdk.AddTool(srv, &sdk.Tool{ //nolint:exhaustruct_v5 // only the name matters here
		Name: readmeTool,
	}, func(
		context.Context, *sdk.CallToolRequest, hostedIn,
	) (*sdk.CallToolResult, any, error) {
		return &sdk.CallToolResult{ //nolint:exhaustruct_v5 // only the text matters here
			Content: []sdk.Content{&sdk.TextContent{
				Text: "Trust tier: re-checked", Meta: nil, Annotations: nil,
			}},
		}, nil, nil
	})

	mux := http.NewServeMux()
	mux.Handle("/mcp", sdk.NewStreamableHTTPHandler(
		func(*http.Request) *sdk.Server { return srv }, nil,
	))
	mux.HandleFunc("/v0/packages/", func(out http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/recheck/signed") {
			out.WriteHeader(http.StatusNotFound)

			return
		}

		write(out, `{"versions":[{"version":"1.0.0","via":"ci","trust_tier":"re-checked"}]}`)
	})

	site := httptest.NewServer(mux)
	t.Cleanup(site.Close)

	out, bad := call(
		t,
		start(t, newServer(site.URL, nil)),
		readmeTool,
		map[string]any{nameKey: jsonPkg},
	)
	if bad || !strings.HasPrefix(out, "Trust tier: ci-built, re-checked by an older check") {
		t.Errorf("readme = %v %q", bad, out)
	}
}

func TestToolsShowTheEnforcedTier(t *testing.T) {
	t.Parallel()

	hub := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/recheck/signed"):
			out.WriteHeader(http.StatusNotFound)
		case r.URL.Path == "/v0/search":
			write(out, `{"packages":[{"owner":"github.com/acme","name":"json","latest":"1.0.0",`+
				`"latest_recheck":{"status":"rechecked"}}]}`)
		default:
			write(out, `{"name":"json","versions":[{"version":"1.0.0","via":"ci",`+
				`"trust_tier":"re-checked","recheck":{"status":"rechecked"}}]}`)
		}
	}))
	t.Cleanup(hub.Close)

	session := start(t, newServer(hub.URL, nil))

	const note = "without a signature, which min_tier does not count"

	out, bad := call(t, session, "info", map[string]any{nameKey: jsonPkg})
	if bad || !strings.Contains(out, `"trust_tier":"ci-built"`) || !strings.Contains(out, note) {
		t.Errorf("info = %q", out)
	}

	out, bad = call(t, session, "search", map[string]any{queryKey: jsonWord})
	if bad || !strings.Contains(out, note) {
		t.Errorf("search = %q", out)
	}
}

func asMap(value any) map[string]any {
	out, ok := value.(map[string]any)
	if !ok {
		return nil
	}

	return out
}

func asList(value any) []any {
	out, ok := value.([]any)
	if !ok {
		return nil
	}

	return out
}
