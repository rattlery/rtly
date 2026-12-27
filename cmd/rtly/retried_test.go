package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
)

const mayHaveArrived = "the publish may have arrived"

// busyThenExists answers each publish with a bare 503 and then VERSION_EXISTS.
func busyThenExists(t *testing.T, rest http.Handler) http.Handler {
	t.Helper()

	var tries int

	return http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		switch {
		case req.URL.Path == tokenPath:
			reply(t, resp, `{"value":"jwt"}`)
		case req.URL.Path == oidcPath:
			reply(t, resp, `{"pass":"p1","login":"bot"}`)
		case !strings.HasSuffix(req.URL.Path, "/publish"):
			rest.ServeHTTP(resp, req)
		case tries%2 == 0:
			tries++

			resp.WriteHeader(http.StatusServiceUnavailable)
		default:
			tries++

			resp.WriteHeader(http.StatusConflict)
			reply(t, resp, `{"code":"VERSION_EXISTS","error":"VERSION_EXISTS"}`)
		}
	})
}

func TestARetriedPublishThatExistsChecksTheLiveArchive(t *testing.T) {
	before := hub.Sleep
	hub.Sleep = func(context.Context, time.Duration) bool { return true }

	t.Cleanup(func() { hub.Sleep = before })

	tarball := fetchtest.TarWith(t, "module a\n")
	data := zipped(t, tarball)
	live := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Now(), Claims: provedClaims, Data: tarball},
	})

	srv := httptest.NewServer(busyThenExists(t, live.Server.Config.Handler))
	t.Cleanup(srv.Close)
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("GITHUB_STEP_SUMMARY", "")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", srv.URL+"/token")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "req")

	var out bytes.Buffer

	deps := env{
		stdin: strings.NewReader(""), stdout: &out, errlog: nil, progress: nil, canPublish: false,
		client: &hub.Client{Base: srv.URL, HTTP: srv.Client()},
	}
	rel := release{
		runner: nil, name: libName, version: ver100, signature: "", folder: "", confirmed: "",
		archive: data, claims: []byte("c"), hubWarnings: nil,
		signLocally: false, inCI: false, checked: false, hubLimit: false,
	}

	err := upload(t.Context(), deps, &rel)
	if err != nil || !strings.Contains(out.String(), "Published "+libName+" "+ver100+"\n") {
		t.Fatal(err, out.String())
	}

	out.Reset()

	rel.archive = []byte("other")

	err = upload(t.Context(), deps, &rel)
	for _, want := range []string{
		mayHaveArrived,
		"Check with rtly info " + libName + "@" + ver100,
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v lacks %q", err, want)
		}
	}
}
