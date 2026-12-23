package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const functionMatches = `{"total":2,"any_word":false,"page":1,"per_page":20,"new_field":{"a":1},"functions":[` +
	`{"package":"acme/lib","version":"1.0.0","library":"core","function":"sort","kind":"function",` +
	`"signature":"fn sort(v: &mut [u8])","contract":"requires { a }\nensures { sorted v.new }",` +
	`"status":"proved","proved":true,"url":"https://example.test/a","extra":[1]},` +
	`{"package":"acme/two","version":"0.2.0","function":"find","contract":"ensures { result }",` +
	`"status":"assumed","proved":false,"url":"https://example.test/b",` +
	`"full_contract":"https://example.test/full"}]}`

func functionsHub(t *testing.T, body string) {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v0/search/functions" || req.URL.Query().Get("q") != "sort it" {
			http.NotFound(resp, req)

			return
		}

		_, err := io.WriteString(resp, body)
		if err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("RTLY_HUB", srv.URL)
	t.Chdir(t.TempDir())
}

func TestSearchFunctionsPrintsEachMatch(t *testing.T) { //nolint:paralleltest // t.Chdir
	functionsHub(t, functionMatches)

	code, out, errText := runCLI(t, cmdSearch, flagFunctions, "sort", "it")
	want := "github.com/acme/lib  1.0.0\n    core::sort\n    fn sort(v: &mut [u8])\n    requires { a }\n" +
		"    ensures { sorted v.new }\n    Proof: proved.\n" +
		"github.com/acme/two  0.2.0\n    find\n    ensures { result }\n    Proof: assumed.\n" +
		"    Full contract: https://example.test/full\n"

	if code != exitOK || out != want {
		t.Fatalf("code %d, out %q, err %q", code, out, errText)
	}
}

func TestSearchFunctionsAsJSON(t *testing.T) { //nolint:paralleltest // t.Chdir
	functionsHub(t, functionMatches)

	code, out, errText := runCLI(
		t,
		cmdSearch,
		"sort",
		"it",
		flagFunctions,
		flagJSON,
		flagLimit,
		"1",
	)
	if code != exitOK || !strings.Contains(out, `"signature": "fn sort(v: `) ||
		!strings.Contains(out, `"total": 2`) || strings.Contains(out, "github.com/acme/two") {
		t.Fatalf("code %d, out %q, err %q", code, out, errText)
	}
}

func TestSearchFunctionsFindsNothing(t *testing.T) { //nolint:paralleltest // t.Chdir
	functionsHub(t, `{"total":0,"functions":[]}`)

	code, out, errText := runCLI(t, cmdSearch, flagFunctions, "sort", "it")
	if code != exitOK || out != "No functions match \"sort it\".\n" {
		t.Fatalf("code %d, out %q, err %q", code, out, errText)
	}
}
