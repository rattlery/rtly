package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func shortNamedHub(t *testing.T, page int, extra ...string) {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		body := `{"packages":[{"owner":"acme","name":"lib","latest":"1.0.0","tier":"proved",` +
			`"deprecated":{"message":"moved","successor":"acme/new"},"contracts":"1 of 3 functions"}],"total":1}`

		switch {
		case req.URL.Path == searchPath:
		case req.URL.Path == "/v0/packages/github.com/acme/lib" && page == http.StatusOK:
			body = `{"versions":[{"version":"1.0.0","tier":"proved","via":"ci",` +
				`"recheck":{"status":"rechecked"}` + strings.Join(extra, "") + `}]}`
		default:
			resp.WriteHeader(page)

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

func TestSearchSkipsADisputedReCheck(t *testing.T) { //nolint:paralleltest // t.Chdir
	shortNamedHub(t, http.StatusOK, `,"disputed":"wrong sums"`)

	out := mustRun(t, cmdSearch, "lib")
	if !strings.Contains(out, "proved by publisher, not re-checked") {
		t.Fatal(out)
	}

	out = mustRun(t, cmdSearch, "lib", "--json")
	if strings.Contains(out, `"trust": "re-checked"`) {
		t.Fatal(out)
	}
}

func TestSearchPrintsFullNamesAndTheCheck(t *testing.T) { //nolint:paralleltest // t.Chdir
	shortNamedHub(t, http.StatusOK)

	out := mustRun(t, cmdSearch, "lib")
	for _, want := range []string{
		"github.com/acme/lib 1.0.0  ", "Use github.com/acme/new instead",
		"  re-checked, proved contracts: 1 of 3 functions\n",
	} {
		if !strings.Contains(out, want) {
			t.Error(want, out)
		}
	}

	out = mustRun(t, cmdSearch, "lib", "--json")
	if !strings.Contains(out, `"owner": "github.com/acme"`) ||
		!strings.Contains(out, `"trust": "re-checked"`) {
		t.Fatal(out)
	}
}

func TestSearchJSONSaysAFailedLookup(t *testing.T) { //nolint:paralleltest // t.Chdir
	shortNamedHub(t, http.StatusNotImplemented)

	out := mustRun(t, cmdSearch, "lib", "--json")
	for _, want := range []string{
		`"recheck": "Not looked up"`, `"proof": "Not looked up"`,
		`"warnings": [`, "contracts and re-checks could not be looked up",
	} {
		if !strings.Contains(out, want) {
			t.Error(want, out)
		}
	}
}

func TestInfoPutsTrustAndCoverageFirst(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := oneHub(t)
	served.Package = `{"versions":[{"version":"1.0.0","tier":"proved","via":"ci",` +
		`"recheck":{"status":"rechecked"},"public_functions":3,"proved_contract_functions":1}],` +
		`"functions":[{"function":"bare","library":"lib"},{"function":"held","ensures":["x"]}],"total":2}`
	served.Verdict = wordSigned

	under := served.Server.Config.Handler
	served.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/functions") {
				under.ServeHTTP(resp, r)

				return
			}

			_, err := io.WriteString(resp, served.Package)
			if err != nil {
				t.Error(err)
			}
		},
	)

	out := mustRun(t, "info", "github.com/acme/lib")
	want := "Trust: re-checked\nProof: Proved by publisher\n" +
		"1 of 3 public functions have a proved contract\n" +
		"Public functions without a contract: 1: lib::bare\n"

	if !strings.Contains(out, want) {
		t.Fatal(out)
	}

	has(t, out, "Public functions with a contract that is not proved: 1\n",
		"\nAdd it: rtly add github.com/acme/lib\n")
	mustRun(t, "info", "github.com/acme/lib", "--functions")

	out = mustRun(t, "info", "github.com/acme/lib", "--json")
	if !strings.Contains(out, `"trust": "re-checked"`) || !strings.Contains(out, `"lib::bare"`) {
		t.Fatal(out)
	}
}
