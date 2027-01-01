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

type firstKeyHub struct {
	token      string
	used       []string
	saved      bool
	wantsFresh bool
}

func (k *firstKeyHub) serve(t *testing.T) *httptest.Server {
	t.Helper()

	replies := map[string]string{
		"/v0/config": `{"github_client_id":"cid","scope":"read:org"}`,
		"/login/device/code": `{"device_code":"d","user_code":"AB-CD",` +
			`"verification_uri":"https://github.com/login/device","expires_in":60,"interval":1}`,
		"/login/oauth/access_token": k.token,
		"/v0/login":                 `{"pass":"fresh","login":"ada"}`,
		pathKeyAdd:                  `{"index":4}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Path == pathKeyAdd {
			k.used = append(k.used, req.Header.Get("Authorization"))

			if k.wantsFresh && req.Header.Get("Authorization") == "Bearer saved" {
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

func (k *firstKeyHub) add(
	t *testing.T,
) (code int, out, errText string) { //nolint:nonamedreturns // names document three results
	t.Helper()

	keyring.MockInit()
	t.Setenv("RTLY_KEY", filepath.Join(t.TempDir(), "owner.key"))
	t.Setenv("GITLAB_CI", "")
	t.Setenv("GITHUB_ACTIONS", "")

	code, _, errText = runCLI(t, cmdKey, "new")
	if code != exitOK {
		t.Fatal(code, errText)
	}

	srv := k.serve(t)
	before := http.DefaultTransport
	http.DefaultTransport = toFakeGitHub{base: before, host: strings.TrimPrefix(srv.URL, "http://")}

	t.Cleanup(func() { http.DefaultTransport = before })
	t.Setenv("RTLY_HUB", srv.URL)

	if k.saved {
		err := keep.Default(srv.URL).Save(keep.Entry{Pass: "saved", Login: ownerName})
		if err != nil {
			t.Fatal(err)
		}
	}

	code, out, errText = runCLI(t, cmdKey, "add", keyOwner, "--yes")

	entry, found := keep.Default(srv.URL).Load()
	if found != k.saved || (k.saved && entry.Pass != "saved") {
		t.Fatalf("saved login changed: %v %+v", found, entry)
	}

	return code, out, errText
}

const signedIn = `{"access_token":"ghtok"}`

//nolint:paralleltest // the keyring mock and the default transport are process-wide
func TestFirstKeySignsInAgainAndKeepsTheSavedLogin(t *testing.T) {
	hubFake := &firstKeyHub{token: signedIn, used: nil, saved: true, wantsFresh: true}

	code, out, errText := hubFake.add(t)
	if code != exitOK || !strings.Contains(out, "fresh GitHub sign-in") ||
		!strings.Contains(out, "AB-CD") || !strings.Contains(out, "Signed in to GitHub as ada\n") ||
		!strings.Contains(out, "log entry 4") {
		t.Fatalf("exit %d: %s %s", code, out, errText)
	}

	if strings.Join(hubFake.used, ",") != "Bearer saved,Bearer fresh" {
		t.Fatal(hubFake.used)
	}
}

//nolint:paralleltest // the keyring mock and the default transport are process-wide
func TestKeyAddAgainstAHubThatAsksNothingNewUsesTheSavedLogin(t *testing.T) {
	hubFake := &firstKeyHub{token: signedIn, used: nil, saved: true, wantsFresh: false}

	code, out, errText := hubFake.add(t)
	if code != exitOK || strings.Contains(out, "AB-CD") || strings.Contains(out, "Signed in") ||
		!strings.Contains(out, "log entry 4") {
		t.Fatalf("exit %d: %s %s", code, out, errText)
	}

	if strings.Join(hubFake.used, ",") != "Bearer saved" {
		t.Fatal(hubFake.used)
	}
}

//nolint:paralleltest // the keyring mock and the default transport are process-wide
func TestKeyAddWithoutASavedLoginNamesTheAccount(t *testing.T) {
	hubFake := &firstKeyHub{token: signedIn, used: nil, saved: false, wantsFresh: true}

	code, out, errText := hubFake.add(t)
	if code != exitOK || !strings.Contains(out, "Signed in to GitHub as ada\n") {
		t.Fatalf("exit %d: %s %s", code, out, errText)
	}

	if strings.Join(hubFake.used, ",") != "Bearer fresh" {
		t.Fatal(hubFake.used)
	}
}

//nolint:paralleltest // the keyring mock and the default transport are process-wide
func TestKeyAddSaysTheKeyWasNotAddedWhenTheSignInFails(t *testing.T) {
	for _, attempt := range []struct {
		reason string
		saved  bool
	}{{"access_denied", true}, {"expired_token", true}, {"access_denied", false}} {
		t.Run(attempt.reason, func(t *testing.T) {
			hubFake := &firstKeyHub{
				saved:      attempt.saved,
				used:       nil,
				token:      `{"error":"` + attempt.reason + `"}`,
				wantsFresh: true,
			}

			code, out, errText := hubFake.add(t)
			if code != exitRefused || !strings.Contains(errText, "the key was not added") ||
				!strings.Contains(errText, "Run the command again") ||
				strings.Contains(out+errText, "--remember") {
				t.Fatalf("exit %d: %s %s", code, out, errText)
			}

			if strings.Contains(strings.Join(hubFake.used, ","), "fresh") {
				t.Fatal(hubFake.used)
			}
		})
	}
}
