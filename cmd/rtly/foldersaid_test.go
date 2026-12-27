package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
)

func TestPublishNamesTheFolder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case tokenPath:
			reply(t, resp, `{"value":"jwt"}`)
		case oidcPath:
			reply(t, resp, `{"pass":"p1","login":"bot"}`)
		default:
			resp.WriteHeader(http.StatusBadGateway)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", srv.URL+"/token")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "req")

	var out bytes.Buffer

	said := map[string]any{}
	deps := env{
		stdin: strings.NewReader(""), stdout: replyInto(&out, said), errlog: nil, progress: nil,
		canPublish: false, client: &hub.Client{Base: srv.URL, HTTP: srv.Client()},
	}
	rel := release{
		runner: nil, name: pkgAB, version: ver100, signature: "", folder: "clients/hex",
		confirmed: "", archive: []byte("a"), claims: []byte("c"), hubWarnings: nil,
		signLocally: false, inCI: false, checked: false, hubLimit: false,
	}

	err := upload(t.Context(), deps, &rel)
	if err == nil || !strings.Contains(out.String(), "Folder: clients/hex\n") ||
		said["folder"] != "clients/hex" {
		t.Fatal(err, said, out.String())
	}
}
