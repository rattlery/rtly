package fetch_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

// failsOnce answers its first request with a fault, so that the run goes to the mirror.
func failsOnce(t *testing.T, then http.Handler) string {
	t.Helper()

	var failed atomic.Bool

	return serve(t, func(resp http.ResponseWriter, req *http.Request) {
		if !failed.Swap(true) {
			resp.WriteHeader(http.StatusInternalServerError)

			return
		}

		then.ServeHTTP(resp, req)
	})
}

// junkUnder is a copy of the hub with junk for every path under prefix.
func junkUnder(
	t *testing.T, then http.Handler, prefix string, served *atomic.Int64,
) string {
	t.Helper()

	return serve(t, func(resp http.ResponseWriter, req *http.Request) {
		switch {
		case strings.HasPrefix(req.URL.Path, prefix):
			served.Add(1)
			junk(resp, req)
		case strings.HasPrefix(req.URL.Path, "/v0/packages/"):
			_, _ = resp.Write([]byte("{}")) //nolint:errcheck // a test server
		default:
			then.ServeHTTP(resp, req)
		}
	})
}

func TestABadLogFileOnTheMirrorIsTakenFromTheFilesHost(t *testing.T) {
	t.Parallel()

	for _, prefix := range []string{"/log/entries/", "/log/tile/"} {
		served := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: fetchtest.Tar(t)})
		hub := served.Server.Config.Handler

		var bad atomic.Int64

		client := served.Client()
		client.CacheDir = t.TempDir()
		client.HubURL = serve(t, status(521))
		client.FilesURL = failsOnce(t, hub)
		client.MirrorURL = junkUnder(t, hub, prefix, &bad)

		_, err := client.Add(context.Background(), t.TempDir(), acmeLib)
		if err != nil || bad.Load() == 0 {
			t.Error(prefix, bad.Load(), err)
		}
	}
}

func TestABadRootFileOnTheMirrorIsTakenFromTheFilesHost(t *testing.T) {
	t.Parallel()

	site := newRootSite(t)
	site.body = site.sign(t, 1)
	hub := site.hub.Server.Config.Handler

	var bad atomic.Int64

	client := site.client(t)
	client.HTTP = nil
	client.FilesURL = failsOnce(t, http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if req.URL.Path == rootJSON {
				_, _ = resp.Write(site.body) //nolint:errcheck // a test server

				return
			}

			hub.ServeHTTP(resp, req)
		}))
	client.MirrorURL = junkUnder(t, hub, rootJSON, &bad)

	err := add(t, client, t.TempDir())
	if err != nil || bad.Load() == 0 {
		t.Fatal(bad.Load(), err)
	}
}

func TestClaimsReadFromTheMirrorAreThereOffline(t *testing.T) {
	t.Parallel()

	data := fetchtest.Tar(t)
	served := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: data})
	path := "/a/" + sumOf(data)

	client := served.Client()
	client.CacheDir, client.Reuse = t.TempDir(), true
	client.FilesURL = serve(t, status(521))
	client.MirrorURL = served.Server.URL

	_, err := client.FilesOrMirror(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}

	offline, _ := offlineClient(t, served, client.CacheDir)
	offline.FilesURL, offline.MirrorURL = client.FilesURL, client.MirrorURL

	got, err := offline.FilesOrMirror(context.Background(), path)
	if err != nil || sumOf(got) != sumOf(data) {
		t.Fatal(err)
	}
}

func TestABusyHubNeverSendsARunToTheMirror(t *testing.T) {
	t.Parallel()

	data := fetchtest.Tar(t)
	served := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: data})

	for name, test := range map[string]struct {
		after string
		want  string
	}{
		"a wait too long to sit out": {after: "3600", want: "the hub is busy (429): try again"},
		"a short wait, then a block": {after: "1", want: "451"},
	} {
		var asked, mirrored atomic.Int64

		client := served.Client()
		client.CacheDir = t.TempDir()
		client.FilesURL = serve(t, status(521))
		client.MirrorURL = serve(t, func(resp http.ResponseWriter, req *http.Request) {
			mirrored.Add(1)
			served.Server.Config.Handler.ServeHTTP(resp, req)
		})
		client.HubURL = serve(t, func(resp http.ResponseWriter, _ *http.Request) {
			if asked.Add(1) == 1 || test.after != "1" {
				resp.Header().Set("Retry-After", test.after)
				resp.WriteHeader(http.StatusTooManyRequests)

				return
			}

			resp.WriteHeader(http.StatusUnavailableForLegalReasons)
		})

		_, err := fetch.Download(context.Background(), client, sumOf(data))
		if err == nil || errors.Is(err, fetch.ErrVerify) ||
			!strings.Contains(err.Error(), test.want) {
			t.Error(name, err)
		}

		if mirrored.Load() != 0 {
			t.Error(name, "the mirror was asked")
		}
	}
}
