package mcp_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type hostedIn struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Item    string `json:"item,omitempty"`
}

func hostedHub(t *testing.T) string {
	t.Helper()

	srv := sdk.NewServer(&sdk.Implementation{
		Name: hubName, Version: "1", Title: "", Description: "", WebsiteURL: "", Icons: nil,
	}, nil)

	for _, name := range []string{contracts, readmeTool} {
		sdk.AddTool(srv, &sdk.Tool{ //nolint:exhaustruct_v5 // only the name matters here
			Name: name,
		}, func(
			_ context.Context, _ *sdk.CallToolRequest, in hostedIn,
		) (*sdk.CallToolResult, any, error) {
			return &sdk.CallToolResult{ //nolint:exhaustruct_v5 // only the text matters here
				Content: []sdk.Content{&sdk.TextContent{
					Text: name + "|" + in.Name + "|" + in.Version + "|" + in.Item,
					Meta: nil, Annotations: nil,
				}},
			}, nil, nil
		})
	}

	mux := http.NewServeMux()
	mux.Handle("/mcp", sdk.NewStreamableHTTPHandler(
		func(*http.Request) *sdk.Server { return srv }, nil,
	))

	site := httptest.NewServer(mux)
	t.Cleanup(site.Close)

	return site.URL
}

func TestContractsAndReadmeAskTheHub(t *testing.T) {
	t.Parallel()

	session := start(t, newServer(hostedHub(t), nil))

	out, bad := call(t, session, "contracts", map[string]any{
		nameKey: jsonPkg, versionKey: v100, "item": "parse",
	})
	if bad || out != "contracts|"+jsonPkg+"|"+v100+"|parse" {
		t.Errorf("contracts = %v %q", bad, out)
	}

	out, bad = call(t, session, "readme", map[string]any{nameKey: jsonPkg})
	if bad || out != "readme|"+jsonPkg+"||" {
		t.Errorf("readme = %v %q", bad, out)
	}

	out, bad = call(t, start(t, newServer("http://127.0.0.1:1", nil)), "readme",
		map[string]any{nameKey: jsonPkg})
	if !bad || !strings.Contains(out, "127.0.0.1") {
		t.Errorf("unreachable = %v %q", bad, out)
	}
}

func TestInfoSaysCoverageNotCheckedYet(t *testing.T) {
	t.Parallel()

	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		write(w, `{"public_functions":11,"proved_contract_functions":0,`+
			`"claims":{"properties":[{"status":"unchecked"}]}}`)
	}))
	t.Cleanup(site.Close)

	session := start(t, newServer(site.URL, nil))

	out, bad := call(t, session, "info", map[string]any{nameKey: jsonPkg, "version": "1.0.0"})
	want := `"coverage":"11 public functions, contracts not checked yet"`

	if bad || !strings.Contains(out, want) {
		t.Errorf("info = %q", out)
	}
}

func TestInfoSaysCoverage(t *testing.T) {
	t.Parallel()

	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		write(w, `{"name":"json","public_functions":11,"proved_contract_functions":3}`)
	}))
	t.Cleanup(site.Close)

	session := start(t, newServer(site.URL, nil))

	out, bad := call(t, session, "info", map[string]any{nameKey: jsonPkg})
	want := `"coverage":"3 of 11 public functions have a proved contract"`

	if bad || !strings.Contains(out, want) {
		t.Errorf("info = %q", out)
	}
}
