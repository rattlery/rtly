package fetch_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

// lagging is a mirror whose checkpoint is the one the hub has now, whatever the log does later.
func lagging(t *testing.T, served *fetchtest.Hub) string {
	t.Helper()

	handler := served.Server.Config.Handler
	answer := httptest.NewRecorder()
	handler.ServeHTTP(answer, httptest.NewRequestWithContext(
		t.Context(), http.MethodGet, "/log/checkpoint", nil))

	old := answer.Body.Bytes()

	return serve(t, func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/log/checkpoint" {
			_, _ = resp.Write(old) //nolint:errcheck // a test server

			return
		}

		handler.ServeHTTP(resp, req)
	})
}

// pinnedPast is a project that saw the log after it grew past the lagging mirror.
//
//nolint:gocritic,revive // nonamedreturns forbids the names they ask for
func pinnedPast(t *testing.T) (*fetchtest.Hub, *fetch.Client, string, string) {
	t.Helper()

	served := newHub(t)
	mirror := lagging(t, served)
	served.Grow(t)

	client := served.Client()
	client.CacheDir = t.TempDir()
	dir := t.TempDir()

	err := add(t, client, dir)
	if err != nil {
		t.Fatal(err)
	}

	return served, client, dir, mirror
}

// later is the client of a later run, with the hub away.
func later(t *testing.T, served *fetchtest.Hub, files, mirror string) *fetch.Client {
	t.Helper()

	client := served.Client()
	client.CacheDir = t.TempDir()
	client.HubURL = serve(t, status(521))
	client.FilesURL, client.MirrorURL = files, mirror

	return client
}

func TestAMirrorBehindThePinIsNoTamperAlarm(t *testing.T) {
	t.Parallel()

	served, _, dir, mirror := pinnedPast(t)

	err := add(t, later(t, served, serve(t, status(521)), mirror), dir)
	if !errors.Is(err, fetch.ErrNetwork) || errors.Is(err, fetch.ErrVerify) ||
		!strings.Contains(err.Error(), "is behind") {
		t.Fatal(err)
	}
}

func TestAMirrorBehindALockRowIsNoTamperAlarm(t *testing.T) {
	t.Parallel()

	served := newHub(t)
	mirror := lagging(t, served)
	served.AddPackage(t, "acme", "two", map[string][]byte{v100: fetchtest.Tar(t)})

	client := later(t, served, serve(t, status(521)), mirror)

	_, err := client.Add(context.Background(), t.TempDir(), "github.com/acme/two")
	if !errors.Is(err, fetch.ErrNetwork) || errors.Is(err, fetch.ErrVerify) {
		t.Fatal(err)
	}
}

//nolint:paralleltest // SetFilesWait changes package variables
func TestASlowFilesHostWinsOverALaggingMirror(t *testing.T) {
	t.Cleanup(fetch.SetFilesWait(100*time.Millisecond, time.Second))

	served, _, dir, mirror := pinnedPast(t)
	handler := served.Server.Config.Handler
	slow := serve(t, func(resp http.ResponseWriter, req *http.Request) {
		select {
		case <-time.After(400 * time.Millisecond):
			handler.ServeHTTP(resp, req)
		case <-req.Context().Done():
		}
	})

	err := add(t, later(t, served, slow, mirror), dir)
	if err != nil {
		t.Fatal(err)
	}
}

func TestARewrittenLogStillRaisesTheAlarm(t *testing.T) {
	t.Parallel()

	for _, from := range []string{"the hub", "the files host", "the mirror"} {
		served, client, dir, _ := pinnedPast(t)
		served.Rewrite(t)

		if from != "the hub" {
			client = later(t, served, served.Server.URL, "")
		}

		if from == "the mirror" {
			client.FilesURL, client.MirrorURL = serve(t, status(521)), served.Server.URL
		}

		client.Warnings = io.Discard

		err := add(t, client, dir)
		if !errors.Is(err, fetch.ErrVerify) {
			t.Error(from, err)
		}
	}
}

func TestAStaleOrJunkRootOnTheMirrorKeepsTheSavedKeys(t *testing.T) {
	t.Parallel()

	for _, fault := range []string{"junk", "older"} {
		site := newRootSite(t)
		older := site.sign(t, 1)
		site.body = site.sign(t, 2)

		err := add(t, site.client(t), t.TempDir())
		if err != nil {
			t.Fatal(err)
		}

		bad := older
		if fault == "junk" {
			bad = []byte("blocked by your network")
		}

		handler := site.hub.Server.Config.Handler
		client := site.client(t)
		client.HTTP = nil
		client.FilesURL = serve(t, status(521))
		client.MirrorURL = serve(t, func(resp http.ResponseWriter, req *http.Request) {
			if req.URL.Path == rootJSON {
				_, _ = resp.Write(bad) //nolint:errcheck // a test server

				return
			}

			handler.ServeHTTP(resp, req)
		})

		err = add(t, client, t.TempDir())
		if err != nil {
			t.Error(fault, err)
		}
	}
}

func TestARefusedPackagePageKeepsTheSavedKeyRules(t *testing.T) {
	t.Parallel()

	var refused atomic.Bool

	srv := serve(t, func(resp http.ResponseWriter, _ *http.Request) {
		if refused.Load() {
			resp.WriteHeader(http.StatusForbidden)

			return
		}

		//nolint:errcheck // a test server
		_, _ = resp.Write([]byte(`{"key_required":true,"key_required_from":3}`))
	})
	cache := t.TempDir()
	spec := fetch.Spec{Owner: keyOwner, Name: keyPkg, Version: v100}
	want := &fetch.Want{Spec: spec, Version: v100, SHA256: keySum, Size: 0, Index: 5}
	entry := entryOf()

	check := func(offline bool) error {
		client, err := fetch.New(srv)
		if err != nil {
			t.Fatal(err)
		}

		client.CacheDir, client.Offline, client.Reuse = cache, offline, false
		client.MirrorURL, client.FilesURL = "", srv

		return client.PublisherCheck(context.Background(), &entry, want)
	}

	if !errors.Is(check(false), fetch.ErrVerify) {
		t.Fatal("the rule was not applied")
	}

	refused.Store(true)

	_ = check(false) //nolint:errcheck // an online refusal is passed over

	err := check(true)
	if !errors.Is(err, fetch.ErrVerify) {
		t.Fatal(err)
	}
}
