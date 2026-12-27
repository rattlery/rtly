package main

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
)

func TestADroppedContractIsSaidBeforeTheUpload(t *testing.T) {
	live := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {
			Time: time.Now(), Claims: claimsNaming("a", "b"), Data: fetchtest.Tar(t),
		},
	})

	var out bytes.Buffer

	said := ""
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		switch {
		case req.URL.Path == tokenPath:
			reply(t, resp, `{"value":"jwt"}`)
		case req.URL.Path == oidcPath:
			reply(t, resp, `{"pass":"p1","login":"bot"}`)
		case strings.HasSuffix(req.URL.Path, "/publish"):
			said = out.String()

			resp.WriteHeader(http.StatusForbidden)
		default:
			live.Server.Config.Handler.ServeHTTP(resp, req)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", srv.URL+"/token")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "req")

	deps := env{
		stdin: strings.NewReader(""), stdout: &out, errlog: log.New(&out, "", 0),
		progress: nil, canPublish: false,
		client: &hub.Client{Base: srv.URL, HTTP: srv.Client()},
	}
	rel := release{
		runner: nil, name: libName, version: nextPatch, signature: "", folder: "", confirmed: "",
		archive: []byte("x"), claims: []byte(claimsNaming("a")), hubWarnings: nil,
		signLocally: false, inCI: false, checked: false, hubLimit: false,
	}

	err := upload(t.Context(), deps, &rel)
	if err == nil || !strings.Contains(said, weakerThan) {
		t.Fatalf("%v: said before the upload: %q", err, said)
	}
}
