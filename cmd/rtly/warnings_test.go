package main

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
)

func TestUploadShowsTheHubsWarnings(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case tokenPath:
			reply(t, resp, `{"value":"jwt"}`)
		case oidcPath:
			reply(t, resp, `{"pass":"p1","login":"bot"}`)
		default:
			reply(t, resp,
				`{"name":"a/b","version":"1.0.0","warnings":["take.read is used twice"]}`)
		}
	}))
	t.Cleanup(srv.Close)

	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", srv.URL+"/token")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "req")

	summary := filepath.Join(t.TempDir(), "summary")
	t.Setenv("GITHUB_STEP_SUMMARY", summary)

	var out, errOut bytes.Buffer

	deps := env{
		stdin:    strings.NewReader(""),
		stdout:   &out,
		errlog:   log.New(&errOut, "", 0),
		progress: nil,
		client:   &hub.Client{Base: srv.URL, HTTP: srv.Client()},

		canPublish: true,
	}

	err := upload(context.Background(), deps, &release{
		folder: "",
		name:   pkgAB, version: ver100, signature: "", archive: nil, claims: nil,
		signLocally: false, inCI: true, checked: true, hubLimit: false, runner: nil,
		hubWarnings: nil, confirmed: "",
	})
	if err != nil || errOut.String() != "warning: take.read is used twice\n" {
		t.Errorf("%v %q", err, errOut.String())
	}

	written, err := os.ReadFile(summary) //nolint:gosec // a temp file
	for _, want := range []string{"## Published github.com/a/b", "No proofs listed.", "take.read is used twice"} {
		if err != nil || !strings.Contains(string(written), want) {
			t.Errorf("%v: %q lacks %q", err, written, want)
		}
	}
}
