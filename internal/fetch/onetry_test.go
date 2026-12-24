package fetch_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

// refusing answers status for the paths holding part and counts how often it was asked for counted.
func refusing(
	t *testing.T,
	inner http.Handler,
	status int,
	part, counted string,
) (string, *atomic.Int32) {
	t.Helper()

	asked := new(atomic.Int32)
	front := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if strings.Contains(req.URL.Path, counted) {
			asked.Add(1)
		}

		if !strings.Contains(req.URL.Path, part) {
			inner.ServeHTTP(resp, req)

			return
		}

		resp.Header().Set("Retry-After", "5")
		resp.WriteHeader(status)
	}))
	t.Cleanup(front.Close)

	return front.URL, asked
}

func TestTheSignedVerdictNoteIsAskedForOnce(t *testing.T) {
	t.Parallel()

	files := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: fetchtest.Tar(t)})

	for _, status := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		client := files.Client()

		var asked *atomic.Int32

		client.HubURL, asked = refusing(
			t, files.Server.Config.Handler, status, "/recheck/signed", "/recheck/signed",
		)

		if client.Unsigned(context.Background(), acmeLib, v100) || asked.Load() != 1 {
			t.Errorf("%d: %d requests", status, asked.Load())
		}
	}
}

func TestTheLastLookupsAreAskedOnceAfterTheCopyStoodIn(t *testing.T) {
	t.Parallel()

	files := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: fetchtest.Tar(t)})
	client := files.Client()

	var asked *atomic.Int32

	client.HubURL, asked = refusing(
		t, files.Server.Config.Handler, http.StatusServiceUnavailable, "/", "/source.json",
	)

	dir := t.TempDir()

	err := os.WriteFile(filepath.Join(dir, "MODULE.bazel"), []byte("module(name = \"x\")\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	_, err = client.Add(context.Background(), dir, acmeLib)
	if err != nil || asked.Load() != 1 {
		t.Fatalf("%d requests: %v", asked.Load(), err)
	}

	client.HubURL, asked = refusing(
		t, files.Server.Config.Handler, http.StatusServiceUnavailable, "/", "/v0/packages/",
	)

	_, _, err = client.Notices(context.Background(), acmeLib, v100)
	if err == nil || asked.Load() < 2 {
		t.Fatalf("a busy hub was not waited out: %d requests, %v", asked.Load(), err)
	}
}
