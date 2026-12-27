package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/pack"
)

// The hub's index holds the digest and size of the unpacked tar.
func TestPublishingTheSameFilesAgainIsNoFault(t *testing.T) {
	_, out, deps := bumpProject(t, takenVersion, "")

	packed, err := pack.Pack(".")
	if err != nil {
		t.Fatal(err)
	}

	live := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		takenVersion: {Time: time.Now(), Claims: provedClaims, Data: unzipped(t, packed.Archive)},
	})
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		switch {
		case req.URL.Path == tokenPath:
			reply(t, resp, `{"value":"jwt"}`)
		case req.URL.Path == oidcPath:
			reply(t, resp, `{"pass":"p1","login":"bot"}`)
		case strings.HasSuffix(req.URL.Path, "/publish"):
			resp.WriteHeader(http.StatusConflict)
			reply(t, resp, `{"code":"VERSION_EXISTS","error":"VERSION_EXISTS"}`)
		default:
			live.Server.Config.Handler.ServeHTTP(resp, req)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", srv.URL+"/token")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "req")

	deps.client.Base, deps.client.HTTP = srv.URL, srv.Client()

	rel := release{
		runner: nil, name: libName, version: takenVersion, signature: "", folder: "", confirmed: "",
		archive: packed.Archive, claims: []byte("c"), hubWarnings: nil,
		signLocally: false, inCI: false, checked: false, hubLimit: false,
	}

	err = prepareHere(deps)
	if err != nil && strings.Contains(err.Error(), "already published") {
		t.Fatal(err)
	}

	err = upload(t.Context(), deps, &rel)
	if err != nil || !strings.Contains(out.String(), "is already published with this archive") {
		t.Fatal(err, out)
	}
}
