package mcp_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInfoSaysCoverageOfOneFunction(t *testing.T) {
	t.Parallel()

	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		write(w, `{"name":"json","public_functions":1,"proved_contract_functions":1}`)
	}))
	t.Cleanup(site.Close)

	session := start(t, newServer(site.URL, nil))

	out, bad := call(t, session, "info", map[string]any{nameKey: jsonPkg})
	if bad || !strings.Contains(out, `"coverage":"1 of 1 public function has a proved contract"`) {
		t.Errorf("info = %q", out)
	}
}
