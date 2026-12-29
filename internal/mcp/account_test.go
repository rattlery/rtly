package mcp_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/zalando/go-keyring"
)

const (
	loginTool  = "start_login"
	statusTool = "get_login_status"
	createTool = "create_project"
)

func clearEnv(t *testing.T) {
	t.Helper()

	for _, name := range []string{
		"GITHUB_ACTIONS", "GITLAB_CI", "CI", "RTLY_HUB", "RTLY_MIRROR", "RTLY_FILES",
		"RTLY_WITNESS_KEYS", "RTLY_WITNESS_QUORUM", "RTLY_NO_STATS", "DO_NOT_TRACK",
		"ACTIONS_ID_TOKEN_REQUEST_URL", "RTLY_ID_TOKEN",
	} {
		t.Setenv(name, "")

		err := os.Unsetenv(name)
		if err != nil {
			t.Fatal(err)
		}
	}
}

func clean(t *testing.T, said string) {
	t.Helper()

	if strings.Contains(said, "SECRET") {
		t.Error("a secret in the output:", said)
	}
}

func loginHub(t *testing.T) *httptest.Server {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("/v0/config", func(w http.ResponseWriter, _ *http.Request) {
		write(w, `{"github_client_id":"cid","scope":"read:org"}`)
	})
	mux.HandleFunc("/v0/login", func(w http.ResponseWriter, _ *http.Request) {
		write(w, `{"pass":"SECRETPASS","login":"acme"}`)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return srv
}

func githubDevice(t *testing.T, confirmed, codes *atomic.Int32) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login/device/code" {
			codes.Add(1)
			write(resp, `{"device_code":"SECRETDEVICE","user_code":"AB-CD",`+
				`"verification_uri":"https://github.com/login/device","expires_in":60,"interval":1}`)

			return
		}

		if confirmed.Load() == 0 {
			write(resp, `{"error":"authorization_pending"}`)

			return
		}

		write(resp, `{"access_token":"SECRETTOKEN"}`)
	}))
	t.Cleanup(srv.Close)

	return srv
}

//nolint:paralleltest // the keyring mock and the environment are process-wide
func TestLoginWaitsForThePersonAndShowsNoSecret(t *testing.T) {
	keyring.MockInit()
	clearEnv(t)

	var confirmed, codes atomic.Int32

	srv := newServer(loginHub(t).URL, nil)
	srv.GitHub, srv.Poll = githubDevice(t, &confirmed, &codes).URL, time.Millisecond
	session := start(t, srv)

	before, _ := call(t, session, statusTool, nil)
	if !strings.Contains(before, `"logged_in":false`) || !strings.Contains(before, loginTool) {
		t.Error(before)
	}

	first, failed := call(t, session, loginTool, nil)
	second, _ := call(t, session, loginTool, nil)
	pending, _ := call(t, session, statusTool, nil)

	for _, said := range []string{first, second, pending} {
		clean(t, said)

		if !strings.Contains(said, "AB-CD") {
			t.Error(said)
		}
	}

	if failed || codes.Load() != 1 {
		t.Fatal(failed, codes.Load(), first)
	}

	confirmed.Store(1)

	after := until(t, session, `"logged_in":true`)
	again, _ := call(t, session, loginTool, nil)

	for _, said := range []string{before, after, again} {
		clean(t, said)
	}

	if !strings.Contains(after, `"account":"acme"`) || !strings.Contains(again, "logged_in") {
		t.Error(after, again)
	}
}

func until(t *testing.T, session *sdk.ClientSession, want string) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	for {
		said, _ := call(t, session, statusTool, nil)
		if strings.Contains(said, want) {
			return said
		}

		if ctx.Err() != nil {
			t.Fatal("never:", said)
		}

		time.Sleep(10 * time.Millisecond)
	}
}

func TestNoLoginInCI(t *testing.T) {
	clearEnv(t)
	t.Setenv("GITHUB_ACTIONS", "true")

	said, failed := call(t, start(t, newServer("http://127.0.0.1:1", nil)), loginTool, nil)
	if failed || !strings.Contains(said, "not_needed") {
		t.Error(said)
	}
}

func TestSettingsShowNoSecretAndNoKey(t *testing.T) {
	const wantTier = "kernel-checked"

	clearEnv(t)
	t.Setenv("RTLY_HUB", "https://user:SECRETHUB@hub.example?t=SECRETQUERY")
	t.Setenv("RTLY_MIRROR", "https://SECRETMIRROR@mirror.example")
	t.Setenv("RTLY_WITNESS_KEYS", "mine+SECRETKEY")
	t.Setenv("DO_NOT_TRACK", "1")

	dir := t.TempDir()
	below := filepath.Join(dir, "src")

	err := os.Mkdir(below, 0o750)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(filepath.Join(dir, "rtly.toml"), []byte(
		"min_tier = \""+wantTier+"\"\nwitness_keys = [\"theirs+SECRETKEY\"]\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	said, failed := call(t, start(t, newServer("", nil)), "get_settings",
		map[string]any{dirKey: below})
	clean(t, said)

	var got struct {
		Hub        map[string]string `json:"hub"`
		Trust      map[string]any    `json:"trust"`
		Statistics bool              `json:"statistics"`
	}

	err = json.Unmarshal([]byte(said), &got)
	if failed || err != nil || got.Hub["url"] != "https://hub.example" || got.Statistics ||
		got.Trust["min_tier"] != wantTier || !strings.Contains(said, "theirs") {
		t.Error(said, err)
	}
}

func TestCreateProjectRunsNew(t *testing.T) {
	t.Parallel()

	backend := &fakeBackend{ran: nil, code: 0}
	session := start(t, newServer("http://127.0.0.1:1", backend))

	_, failed := call(t, session, createTool, map[string]any{
		nameKey: "github.com/acme/thing", "license": "MIT", "agents": false, dirKey: "p",
	})
	_, bin := call(t, session, createTool, map[string]any{nameKey: "app", "bin": true})
	said, refused := call(t, session, createTool, map[string]any{nameKey: "--bin"})

	want := "p|new github.com/acme/thing --license MIT --no-agents;.|new app --bin"
	if failed || bin || !refused || strings.Join(backend.ran, ";") != want {
		t.Error(backend.ran, said)
	}
}

func TestSettingsResolveDirAgainstTheStartFolder(t *testing.T) {
	clearEnv(t)

	root := t.TempDir()

	err := os.Mkdir(filepath.Join(root, "sub"), 0o750)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(filepath.Join(root, "rtly.toml"), []byte("min_tier = \"ours\"\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	t.Chdir(root)
	session := start(t, newServer("", nil))
	// Another call's backend moves the process while it runs.
	t.Chdir(t.TempDir())

	for _, args := range []map[string]any{nil, {dirKey: "sub"}} {
		said, failed := call(t, session, "get_settings", args)
		if failed || !strings.Contains(said, `"min_tier":"ours"`) {
			t.Error(args, said)
		}
	}
}

//nolint:paralleltest // the keyring mock and the environment are process-wide
func TestADeniedLoginNamesTheTool(t *testing.T) {
	keyring.MockInit()
	clearEnv(t)

	github := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login/device/code" {
			write(resp, `{"device_code":"d","user_code":"AB-CD","expires_in":60,"interval":1}`)

			return
		}

		write(resp, `{"error":"access_denied"}`)
	}))
	t.Cleanup(github.Close)

	srv := newServer(loginHub(t).URL, nil)
	srv.GitHub, srv.Poll = github.URL, time.Millisecond
	session := start(t, srv)

	call(t, session, loginTool, nil)

	said := until(t, session, "last_login_error")
	if !strings.Contains(said, `call start_login again"`) || strings.Contains(said, "GitHub said") {
		t.Error(said)
	}
}
