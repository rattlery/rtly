package login_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/rattlery/rtly/internal/login"
	"github.com/zalando/go-keyring"
)

func reply(t *testing.T, resp http.ResponseWriter, body string) {
	t.Helper()

	_, err := io.WriteString(resp, body)
	if err != nil {
		t.Error(err)
	}
}

func tokenHandler(t *testing.T, want, pass string) http.HandlerFunc {
	t.Helper()

	return func(resp http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || !strings.Contains(string(body), want) {
			http.Error(resp, "bad", http.StatusBadRequest)

			return
		}

		reply(t, resp, `{"pass":"`+pass+`","login":"acme"}`)
	}
}

func hubServer(t *testing.T) *httptest.Server {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("/v0/config", func(resp http.ResponseWriter, _ *http.Request) {
		reply(t, resp, `{"github_client_id":"cid","scope":"read:org"}`)
	})
	mux.HandleFunc("/v0/login", tokenHandler(t, "ghtok", "p-device"))
	mux.HandleFunc("/v0/login/oidc", tokenHandler(t, "oidctok", "p-ciLogin"))
	mux.HandleFunc("/v0/login/gitlab", tokenHandler(t, "gltok", "p-gitlab"))

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return srv
}

func githubServer(t *testing.T) *httptest.Server {
	t.Helper()

	polls := 0

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login/device/code" {
			if r.FormValue("scope") != "read:org" {
				t.Errorf("scope = %q", r.FormValue("scope"))
			}

			reply(t, resp, `{"device_code":"d","user_code":"AB-CD",`+
				`"verification_uri":"https://github.com/login/device","expires_in":60,"interval":1}`)

			return
		}

		polls++

		if polls < 2 {
			reply(t, resp, `{"error":"authorization_pending"}`)

			return
		}

		reply(t, resp, `{"access_token":"ghtok"}`)
	}))
	t.Cleanup(srv.Close)

	return srv
}

func TestDevice(t *testing.T) {
	t.Parallel()

	github, srv := githubServer(t), hubServer(t)

	var out bytes.Buffer

	client := &hub.Client{Base: srv.URL, HTTP: srv.Client()}
	device := login.New(client, github.Client(), func(string) string { return "" }, &out)
	device.GitHub, device.Poll = github.URL, time.Millisecond

	pass, err := device.Pass(context.Background())
	if err != nil || pass.Token != "p-device" || pass.Login != "acme" {
		t.Fatalf("pass %+v err %v", pass, err)
	}

	if !strings.Contains(out.String(), "AB-CD") ||
		!strings.Contains(out.String(), "https://github.com/login/device") {
		t.Errorf("out = %q", out.String())
	}
}

//nolint:paralleltest // the keyring mock is process-wide
func TestRememberKeepsLogin(t *testing.T) {
	keyring.MockInit()

	github, srv := githubServer(t), hubServer(t)

	var out bytes.Buffer

	client := &hub.Client{Base: srv.URL, HTTP: srv.Client()}
	device := login.New(client, github.Client(), func(string) string { return "" }, &out)
	device.GitHub, device.Poll = github.URL, time.Millisecond
	device.Keep = &keep.Store{Hub: srv.URL, Dir: t.TempDir()}
	device.Remember = true

	_, err := device.Pass(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	device.Remember = false

	pass, err := device.Pass(context.Background())
	if err != nil || pass.Token != "p-device" || pass.Login != "acme" {
		t.Fatalf("pass %+v err %v", pass, err)
	}
}

func TestCI(t *testing.T) {
	t.Parallel()

	tokens := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if r.Header.Get("Authorization") != "Bearer reqtok" ||
			query.Get("audience") != "rattlery.dev" ||
			query.Get("x") != "1" {
			http.Error(resp, "bad", http.StatusForbidden)

			return
		}

		reply(t, resp, `{"value":"oidctok"}`)
	}))
	defer tokens.Close()

	srv := hubServer(t)
	env := map[string]string{
		"GITHUB_ACTIONS": yes, "ACTIONS_ID_TOKEN_REQUEST_URL": tokens.URL + "/?x=1",
		"ACTIONS_ID_TOKEN_REQUEST_TOKEN": "reqtok",
	}
	client := &hub.Client{Base: srv.URL, HTTP: srv.Client()}
	ciLogin := login.New(
		client,
		tokens.Client(),
		func(k string) string { return env[k] },
		new(bytes.Buffer),
	)

	pass, err := ciLogin.Pass(context.Background())
	if err != nil || pass.Token != "p-ciLogin" {
		t.Fatalf("pass %+v err %v", pass, err)
	}

	delete(env, "ACTIONS_ID_TOKEN_REQUEST_URL")

	_, err = ciLogin.Pass(context.Background())
	if !errors.Is(err, login.ErrOIDCPermission) ||
		!strings.Contains(err.Error(), "permissions: id-token: write") {
		t.Errorf("err = %v", err)
	}
}
