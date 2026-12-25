package mcp_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestToolsCallOnlyAFullyProvedVersionReChecked(t *testing.T) {
	t.Parallel()

	for tier, want := range map[string]string{"proved": "re-checked", "partial": "ci-built"} {
		hub := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasSuffix(r.URL.Path, "/recheck/signed"):
				write(out, "{}")
			case r.URL.Path == "/v0/search":
				write(out, `{"packages":[{"owner":"github.com/acme","name":"json",`+
					`"latest":"1.0.0","tier":"`+tier+`","via":"ci",`+
					`"trust_tier":"re-checked"}]}`)
			default:
				write(out, `{"name":"json","versions":[{"version":"1.0.0","via":"ci","tier":"`+tier+
					`","trust_tier":"re-checked"}]}`)
			}
		}))
		t.Cleanup(hub.Close)

		session := start(t, newServer(hub.URL, nil))

		for tool, args := range map[string]map[string]any{
			"info":   {nameKey: jsonPkg},
			"search": {queryKey: jsonWord},
		} {
			out, bad := call(t, session, tool, args)
			if bad || !strings.Contains(out, `"trust_tier":"`+want+`"`) {
				t.Errorf("%s of %s = %q", tool, tier, out)
			}
		}
	}
}
