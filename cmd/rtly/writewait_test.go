package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/hub"
)

func brisk(srv *httptest.Server) *hub.Client {
	const wait = 300 * time.Millisecond

	return &hub.Client{Base: srv.URL, HTTP: srv.Client(), Quiet: wait, Answer: wait}
}

func TestLostWritesNameTheCheck(t *testing.T) {
	hung := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case tokenPath:
			reply(t, resp, `{"value":"jwt"}`)
		case oidcPath:
			reply(t, resp, `{"pass":"p1","login":"bot"}`)
		default:
			_, err := io.Copy(io.Discard, req.Body)
			if err != nil {
				t.Error(err)
			}

			<-hung
		}
	}))

	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(hung) })
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", srv.URL+"/token")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "req")

	var out bytes.Buffer

	deps := env{
		stdin: strings.NewReader(""), stdout: &out, errlog: nil, progress: nil, canPublish: false,
		client: brisk(srv),
	}

	ctx := context.Background()
	rel := release{
		runner: nil, name: pkgAB, version: ver100, signature: "", folder: "", confirmed: "",
		archive: []byte("a"), claims: []byte("c"), hubWarnings: nil,
		signLocally: false, inCI: false, checked: false, hubLimit: false,
	}

	err := withFix(
		upload(ctx, deps, &rel),
		publishRun{ci: false, gitlab: false, archive: false, signed: false, elsewhere: false},
	)
	for _, want := range []string{
		mayHaveArrived,
		"Check with rtly info github.com/a/b@1.0.0 before you publish again",
		"if rtly info does not list that version, run rtly publish again",
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("publish: %v lacks %q", err, want)
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()

	err = yankCmd(ctx, deps, []string{spec, flagReason, leakReason})
	check := "Check with rtly info github.com/a/b@1.0.0 before you run it again"

	if err == nil || !strings.Contains(err.Error(), check) {
		t.Errorf("yank: %v", err)
	}
}

func TestAProxyReplyToPublishNamesTheCheck(t *testing.T) {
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

	deps := env{
		stdin: strings.NewReader(""), stdout: &out, errlog: nil, progress: nil, canPublish: false,
		client: &hub.Client{Base: srv.URL, HTTP: srv.Client()},
	}
	rel := release{
		runner: nil, name: pkgAB, version: ver100, signature: "", folder: "", confirmed: "",
		archive: []byte("a"), claims: []byte("c"), hubWarnings: nil,
		signLocally: false, inCI: false, checked: false, hubLimit: false,
	}

	err := withFix(
		upload(context.Background(), deps, &rel),
		publishRun{ci: false, gitlab: false, archive: false, signed: false, elsewhere: false},
	)
	for _, want := range []string{
		mayHaveArrived,
		"Check with rtly info github.com/a/b@1.0.0 before you publish again",
		"if rtly info does not list that version, run rtly publish again",
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("publish: %v lacks %q", err, want)
		}
	}
}
