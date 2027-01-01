package mcp_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const signedSearch = "/v0/search"

func TestSearchTakesWhetherAReCheckIsSignedFromTheRow(t *testing.T) {
	t.Parallel()

	for signed, note := range map[string]bool{"true": false, "false": true} {
		hub := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
			if r.URL.Path != signedSearch {
				t.Error(r.URL.Path)
			}

			write(out, `{"packages":[{"owner":"github.com/acme","name":"json","latest":"1.0.0",`+
				`"tier":"proved","via":"ci","latest_recheck":{"status":"rechecked","signed":`+signed+`}}]}`)
		}))
		t.Cleanup(hub.Close)

		session := start(t, newServer(hub.URL, nil))

		out, bad := call(t, session, "search", map[string]any{queryKey: jsonWord})
		if bad || strings.Contains(out, `"recheck_note"`) != note {
			t.Errorf("signed %s = %q", signed, out)
		}
	}
}
