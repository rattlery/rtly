package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/zalando/go-keyring"
)

func TestWhoamiShowsTheSavedLogin(t *testing.T) {
	keyring.MockInit()
	t.Setenv("RTLY_HUB", "https://hub.test")

	code, _, errText := runCLI(t, cmdWhoami)
	if code != exitRefused || !strings.Contains(errText, "not logged in") {
		t.Fatalf("code %d, err %q", code, errText)
	}

	err := keep.Default(hub.New().Base).Save(keep.Entry{Pass: "p1", Login: "bea"})
	if err != nil {
		t.Fatal(err)
	}

	code, out, _ := runCLI(t, cmdWhoami)
	if code != exitOK || !strings.HasPrefix(out, "bea on https://hub.test") {
		t.Fatalf("code %d, out %q", code, out)
	}
}

func TestCompletionPrintsAScriptPerShell(t *testing.T) {
	t.Parallel()

	for _, shell := range shells() {
		code, out, _ := runCLI(t, cmdCompletion, shell)
		if code != exitOK || !strings.Contains(out, "whoami") ||
			!strings.Contains(out, "completion") {
			t.Errorf("%s: code %d, out %q", shell, code, out)
		}
	}

	code, _, errText := runCLI(t, cmdCompletion, "tcsh")
	if code != exitUsage || errText == "" {
		t.Fatalf("code %d, err %q", code, errText)
	}
}

func TestSearchAndInfoPrintJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v0/search" {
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

	code, out, errText := runCLI(t, cmdSearch, "semver", "--json")
	if code != exitOK || !strings.Contains(out, `"latest": "0.2.0"`) ||
		strings.Contains(out, "rattlery/semver  ") {
		t.Fatalf("code %d, out %q, err %q", code, out, errText)
	}

	code, _, _ = runCLI(t, cmdSearch, "--json")
	if code != exitUsage {
		t.Fatalf("code %d", code)
	}

	code, _, _ = runCLI(t, cmdInfo, "--json")
	if code != exitUsage {
		t.Fatalf("code %d", code)
	}
}
