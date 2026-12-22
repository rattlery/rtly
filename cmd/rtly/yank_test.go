package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
)

const spec = "a/b@1.0.0"

func reply(t *testing.T, resp http.ResponseWriter, body string) {
	t.Helper()

	_, err := resp.Write([]byte(body))
	if err != nil {
		t.Error(err)
	}
}

const (
	pkgAB      = "a/b"
	leakReason = "leaks the token"
)

func fakeHub(t *testing.T, status int) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/token":
			reply(t, resp, `{"value":"jwt"}`)
		case "/v0/login/oidc":
			reply(t, resp, `{"pass":"p1","login":"bot"}`)
		case "/v0/deprecate", "/v0/undeprecate":
			fakeDeprecate(t, resp, req)
		case "/v0/yank", "/v0/unyank":
			fakeYank(t, resp, req, status)
		default:
			http.NotFound(resp, req)
		}
	}))
	t.Cleanup(srv.Close)

	return srv
}

func fakeDeprecate(t *testing.T, resp http.ResponseWriter, req *http.Request) {
	t.Helper()

	var body map[string]string

	err := json.NewDecoder(req.Body).Decode(&body)
	if err != nil || body["name"] != pkgAB {
		t.Errorf("bad request %v %v", body, err)
	}

	if req.URL.Path == "/v0/deprecate" &&
		(body["message"] != "moved" || body["successor"] != "c/d") {
		t.Errorf("bad deprecation %v", body)
	}

	reply(t, resp, `{"name":"a/b","index":11}`)
}

func fakeYank(t *testing.T, resp http.ResponseWriter, req *http.Request, status int) {
	t.Helper()

	var body map[string]string

	err := json.NewDecoder(req.Body).Decode(&body)
	if err != nil || req.Header.Get("Authorization") != "Bearer p1" ||
		body["name"] != pkgAB || body["version"] != "1.0.0" {
		t.Errorf("bad request %v %v", body, err)
	}

	resp.WriteHeader(status)

	if status != http.StatusOK {
		reply(t, resp, `{"error":"no such version"}`)

		return
	}

	if req.URL.Path == "/v0/yank" && body["reason"] != leakReason {
		t.Errorf("reason = %q", body["reason"])
	}

	reply(t, resp, `{"name":"a/b","version":"1.0.0","index":9,"yanked":true}`)
}

func TestYankCI(t *testing.T) {
	srv := fakeHub(t, http.StatusOK)

	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", srv.URL+"/token")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "req")

	deps := func(out *bytes.Buffer) env {
		return env{
			stdin:    strings.NewReader(""),
			stdout:   out,
			errlog:   nil,
			progress: nil,
			client:   &hub.Client{Base: srv.URL, HTTP: srv.Client()},

			canPublish: false,
			reply:      nil,
		}
	}

	var out bytes.Buffer

	err := yankCmd(context.Background(), deps(&out), []string{spec, flagReason, leakReason})
	if err != nil || out.String() != "Yanked a/b 1.0.0\nlog entry 9\n" {
		t.Errorf("yank: %q %v", out.String(), err)
	}

	out.Reset()

	err = unyankCmd(context.Background(), deps(&out), []string{spec})
	if err != nil || out.String() != "Unyanked a/b 1.0.0\nlog entry 9\n" {
		t.Errorf("unyank: %q %v", out.String(), err)
	}

	out.Reset()

	err = deprecateCmd(
		context.Background(),
		deps(&out),
		[]string{pkgAB, "moved", "--successor=c/d"},
	)
	if err != nil || out.String() != "Deprecated a/b\nlog entry 11\n" {
		t.Errorf("deprecate: %q %v", out.String(), err)
	}

	out.Reset()

	err = undeprecateCmd(context.Background(), deps(&out), []string{pkgAB})
	if err != nil || out.String() != "Undeprecated a/b\nlog entry 11\n" {
		t.Errorf("undeprecate: %q %v", out.String(), err)
	}

	err = yankCmd(context.Background(), deps(&out), []string{pkgAB})
	if exitCode(err, exitRefused) != exitUsage {
		t.Errorf("bad spec: %v", err)
	}
}

func TestYankRefused(t *testing.T) {
	srv := fakeHub(t, http.StatusNotFound)

	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", srv.URL+"/token")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "req")

	var out bytes.Buffer

	deps := env{
		stdin:    strings.NewReader(""),
		stdout:   &out,
		errlog:   nil,
		progress: nil,
		client:   &hub.Client{Base: srv.URL, HTTP: srv.Client()},

		canPublish: false,
		reply:      nil,
	}

	err := yankCmd(context.Background(), deps, []string{spec})
	if err == nil || !strings.Contains(err.Error(), "a/b@1.0.0 does not exist on the hub (404)") ||
		exitCode(err, exitRefused) != exitRefused {
		t.Errorf("err = %v", err)
	}
}
