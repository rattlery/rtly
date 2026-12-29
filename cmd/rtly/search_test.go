package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSearchPrintsMatches(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, r *http.Request) {
		if r.URL.Path != searchPath || r.URL.Query().Get("q") != "sem ver" {
			http.NotFound(resp, r)

			return
		}

		_, err := io.WriteString(resp, `{"packages":[{"owner":"rattlery","name":"semver",`+
			`"description":"Semantic versions.","latest":"0.2.0","tier":"proved"}],"total":1}`)
		if err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()

	t.Setenv("RTLY_HUB", srv.URL)
	t.Chdir(t.TempDir())

	code, out, errText := runCLI(t, cmdSearch, "sem", "ver")
	if code != exitOK || !strings.Contains(out, "rattlery/semver 0.2.0  ") ||
		!strings.Contains(out, "  proved by publisher, not re-checked (unknown)\n") {
		t.Fatalf("code %d, out %q, err %q", code, out, errText)
	}
}

func TestSearchWithoutAMatchPrintsAnEmptyList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		_, err := io.WriteString(resp, `{"packages":[],"total":0}`)
		if err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()

	t.Setenv("RTLY_HUB", srv.URL)
	t.Chdir(t.TempDir())

	code, out, errText := runCLI(t, cmdSearch, "zzqqxx", "--json")
	if code != exitOK || !strings.Contains(out, `"packages": []`) {
		t.Fatalf("code %d, out %q, err %q", code, out, errText)
	}
}

func TestSearchCallsAnImportImported(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, r *http.Request) {
		body := `{"packages":[{"owner":"acme","name":"lib","latest":"1.0.0","tier":"proved"}],"total":1}`
		if r.URL.Path != searchPath {
			body = `{"latest":"1.0.0","versions":[{"version":"1.0.0","tier":"proved","via":"import"}]}`
		}

		_, err := io.WriteString(resp, body)
		if err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()

	t.Setenv("RTLY_HUB", srv.URL)
	t.Chdir(t.TempDir())

	code, out, errText := runCLI(t, cmdSearch, "lib", "--json")
	if code != exitOK || !strings.Contains(out, `"tier": "imported"`) {
		t.Fatalf("code %d, out %q, err %q", code, out, errText)
	}
}

func TestSearchShowsADeprecation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		_, err := io.WriteString(resp, `{"packages":[{"owner":"github.com/acme","name":"lib",`+
			`"latest":"1.0.0","deprecated":{"message":"moved","successor":"github.com/acme/new"}}],"total":1}`)
		if err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()

	t.Setenv("RTLY_HUB", srv.URL)
	t.Chdir(t.TempDir())

	out := mustRun(t, cmdSearch, "lib")
	if !strings.Contains(out, "\n    Deprecated: moved\n    Use github.com/acme/new instead\n") {
		t.Fatal(out)
	}

	out = mustRun(t, cmdSearch, "lib", "--json")
	if !strings.Contains(out, `"successor": "github.com/acme/new"`) {
		t.Fatal(out)
	}
}

func TestSearchNeedsAWord(t *testing.T) {
	t.Chdir(t.TempDir())

	code, _, errText := runCLI(t, cmdSearch)
	if code != exitUsage || errText == "" {
		t.Fatalf("code %d, err %q", code, errText)
	}
}
