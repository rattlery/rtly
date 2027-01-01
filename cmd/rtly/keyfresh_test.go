package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/keep"
	"github.com/zalando/go-keyring"
)

type toFakeGitHub struct {
	base http.RoundTripper
	host string
}

func (f toFakeGitHub) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == "github.com" {
		req = req.Clone(req.Context())
		req.URL.Scheme, req.URL.Host = "http", f.host
	}

	return f.base.RoundTrip(req) //nolint:wrapcheck // a pass-through
}

func freshHub(t *testing.T, used *[]string) *httptest.Server {
	t.Helper()

	replies := map[string]string{
		"/v0/config": `{"github_client_id":"cid","scope":"read:org"}`,
		"/login/device/code": `{"device_code":"d","user_code":"AB-CD",` +
			`"verification_uri":"https://github.com/login/device","expires_in":60,"interval":1}`,
		"/login/oauth/access_token": `{"access_token":"ghtok"}`,
		"/v0/login":                 `{"pass":"fresh","login":"acme"}`,
		pathKeyAdd:                  `{"index":4}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Path == pathKeyAdd {
			*used = append(*used, req.Header.Get("Authorization"))

			if req.Header.Get("Authorization") == "Bearer saved" {
				resp.WriteHeader(http.StatusForbidden)
				reply(t, resp, `{"error":"FRESH_LOGIN_REQUIRED","message":"sign in"}`)

				return
			}
		}

		body, found := replies[req.URL.Path]
		if !found {
			http.NotFound(resp, req)

			return
		}

		reply(t, resp, body)
	}))
	t.Cleanup(srv.Close)

	return srv
}

func TestFirstKeySignsInAgainAndKeepsTheSavedLogin(t *testing.T) {
	keyring.MockInit()
	t.Setenv("RTLY_KEY", filepath.Join(t.TempDir(), "owner.key"))
	t.Setenv("GITLAB_CI", "")
	t.Setenv("GITHUB_ACTIONS", "")

	code, _, errText := runCLI(t, cmdKey, "new")
	if code != exitOK {
		t.Fatal(code, errText)
	}

	used := []string{}
	srv := freshHub(t, &used)
	before := http.DefaultTransport
	http.DefaultTransport = toFakeGitHub{base: before, host: strings.TrimPrefix(srv.URL, "http://")}

	t.Cleanup(func() { http.DefaultTransport = before })
	t.Setenv("RTLY_HUB", srv.URL)

	err := keep.Default(srv.URL).Save(keep.Entry{Pass: "saved", Login: ownerName})
	if err != nil {
		t.Fatal(err)
	}

	code, out, errText := runCLI(t, cmdKey, "add", keyOwner, "--yes")
	if code != exitOK || !strings.Contains(out, "fresh GitHub sign-in") ||
		!strings.Contains(out, "AB-CD") || !strings.Contains(out, "log entry 4") {
		t.Fatalf("exit %d: %s %s", code, out, errText)
	}

	if strings.Join(used, ",") != "Bearer saved,Bearer fresh" {
		t.Fatal(used)
	}

	entry, found := keep.Default(srv.URL).Load()
	if !found || entry.Pass != "saved" {
		t.Fatalf("saved login changed: %v %+v", found, entry)
	}
}
