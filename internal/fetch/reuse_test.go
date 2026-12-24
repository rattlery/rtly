package fetch_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestReuseAsksOnceARunAndRevalidatesTheNextRun(t *testing.T) {
	t.Parallel()

	var full, unchanged atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		resp.Header().Set("ETag", `"v1"`)

		if req.Header.Get("If-None-Match") == `"v1"` {
			unchanged.Add(1)
			resp.WriteHeader(http.StatusNotModified)

			return
		}

		full.Add(1)

		_, _ = io.WriteString(resp, `{"advisories":[{"id":"A1"}]}`) //nolint:errcheck // test server
	}))
	t.Cleanup(srv.Close)

	cache := t.TempDir()

	for range 2 {
		client := new(fetch.Client)
		client.HubURL, client.HTTP, client.CacheDir, client.Reuse = srv.URL, srv.Client(), cache, true

		for range 2 {
			got, err := client.Advisories(context.Background())
			if err != nil || len(got) != 1 || got[0].ID != "A1" {
				t.Fatalf("%v %v", got, err)
			}
		}
	}

	if full.Load() != 1 || unchanged.Load() != 1 {
		t.Errorf("%d full, %d unchanged", full.Load(), unchanged.Load())
	}
}

func TestRememberedBodyIsStillHeldToTheCallersLimit(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(resp, "0123456789") //nolint:errcheck // test server
	}))
	t.Cleanup(srv.Close)

	client := new(fetch.Client)
	client.HubURL, client.HTTP, client.Reuse = srv.URL, srv.Client(), true

	_, err := client.FetchURL(context.Background(), srv.URL+"/a", 100)
	if err != nil {
		t.Fatal(err)
	}

	_, err = client.FetchURL(context.Background(), srv.URL+"/a", 5)
	if !errors.Is(err, fetch.ErrVerify) {
		t.Fatalf("%v", err)
	}
}

func TestRememberedCheckpointIsReadAgainForANewerEntry(t *testing.T) {
	t.Parallel()

	hub := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: fetchtest.Tar(t)})
	client := hub.Client()
	client.Reuse = true
	dir := t.TempDir()

	_, err := client.Info(context.Background(), dir, "github.com/acme/lib")
	if err != nil {
		t.Fatal(err)
	}

	hub.AddPackage(t, "acme", "more", map[string][]byte{v100: fetchtest.Tar(t)})

	_, err = client.Info(context.Background(), dir, "github.com/acme/more")
	if err != nil {
		t.Fatal(err)
	}
}
