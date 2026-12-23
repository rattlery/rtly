package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/zalando/go-keyring"
)

func TestLinkRequests(t *testing.T) {
	t.Parallel()

	var methods []string

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		var body map[string]string

		err := json.NewDecoder(req.Body).Decode(&body)
		if req.URL.Path != "/v0/gitlab/link" || err != nil ||
			req.Header.Get("Authorization") != "Bearer p1" ||
			body["scope"] != ownerName || body["namespace"] != linkedSpace {
			t.Errorf("bad request %s %v %v", req.URL.Path, body, err)
		}

		methods = append(methods, req.Method)

		reply(t, resp, `{"scope":"acme","namespace":"acme/libs"}`)
	}))
	t.Cleanup(srv.Close)

	client := &hub.Client{Base: srv.URL, HTTP: srv.Client()}

	err := client.LinkGitLab(context.Background(), "p1", "acme", linkedSpace)
	if err != nil {
		t.Fatal(err)
	}

	err = client.UnlinkGitLab(context.Background(), "p1", "acme", linkedSpace)
	if err != nil {
		t.Fatal(err)
	}

	if strings.Join(methods, " ") != "POST DELETE" {
		t.Errorf("methods = %v", methods)
	}
}

func TestLinkTakesAScope(t *testing.T) {
	keyring.MockInit()
	t.Setenv("AppData", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GITLAB_CI", "")
	t.Setenv("GITHUB_ACTIONS", "")

	var scopes []string

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		var body map[string]string

		err := json.NewDecoder(req.Body).Decode(&body)
		if err != nil {
			t.Error(err)
		}

		scopes = append(scopes, body["scope"])

		reply(t, resp, `{}`)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("RTLY_HUB", srv.URL)

	err := keep.Default(srv.URL).Save(keep.Entry{Pass: "p1", Login: userName})
	if err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{cmdLink, gitlabName, linkedSpace, ownerName},
		{cmdUnlink, gitlabName, linkedSpace, ownerName},
		{cmdLink, "gitlab", "bea"},
	} {
		code, _, errText := runCLI(t, args...)
		if code != exitOK {
			t.Fatalf("%v: code %d, err %q", args, code, errText)
		}
	}

	if !slices.Equal(scopes, []string{ownerName, ownerName, userName}) {
		t.Errorf("scopes = %v", scopes)
	}
}

func TestLinkUsage(t *testing.T) {
	t.Setenv("GITLAB_CI", "")
	t.Setenv("GITHUB_ACTIONS", "")

	code, _, _ := runCLI(t, cmdLink, "github", "acme")
	if code != exitUsage {
		t.Errorf("provider: exit %d", code)
	}

	code, _, _ = runCLI(t, cmdUnlink, "gitlab")
	if code != exitUsage {
		t.Errorf("missing namespace: exit %d", code)
	}

	t.Setenv("GITLAB_CI", "true")

	var out bytes.Buffer

	err := linkCmd(context.Background(), env{
		stdin: strings.NewReader(
			"",
		),
		stdout:     &out,
		errlog:     nil,
		progress:   nil,
		client:     nil,
		canPublish: false,
	}, []string{"gitlab", ownerName})
	if exitCode(err, exitRefused) != exitUsage {
		t.Errorf("in CI: %v", err)
	}
}
