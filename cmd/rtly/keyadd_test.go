package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
)

const pathKeyAdd = "/v0/key/add"

func TestKeyAddRegistersTheKeyAndSaysSo(t *testing.T) {
	t.Setenv("RTLY_KEY", filepath.Join(t.TempDir(), "owner.key"))

	code, _, errText := runCLI(t, cmdKey, "new")
	if code != exitOK {
		t.Fatal(code, errText)
	}

	sent := map[string]string{}
	srv := keyAddHub(t, sent)

	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GITLAB_CI", "")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", srv.URL+tokenPath)
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "req")

	var out bytes.Buffer

	deps := env{
		stdin: strings.NewReader(""), stdout: &out, errlog: nil, progress: nil,
		client: &hub.Client{Base: srv.URL, HTTP: srv.Client()}, canPublish: false,
	}

	err := keyAdd(context.Background(), deps, keyOwner, keyOpts{signWith: "", rest: nil, yes: true})
	if err != nil {
		t.Fatal(err)
	}

	if sent["owner"] != keyOwner || sent["key"] == "" ||
		!strings.Contains(out.String(), "Added key ") ||
		!strings.Contains(out.String(), "log entry 4\nAlso registered: k9\n") {
		t.Fatal(sent, out.String())
	}
}

func keyAddHub(t *testing.T, sent map[string]string) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case tokenPath:
			reply(t, resp, `{"value":"jwt"}`)
		case oidcPath:
			reply(t, resp, `{"pass":"p1","login":"bot"}`)
		case pathKeyAdd:
			err := json.NewDecoder(req.Body).Decode(&sent)
			if err != nil {
				t.Error(err)
			}

			reply(t, resp, `{"index":4,"other_keys":["k9"]}`)
		default:
			http.NotFound(resp, req)
		}
	}))
	t.Cleanup(srv.Close)

	return srv
}
