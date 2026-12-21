package fetch_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func downHub(t *testing.T) string {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(srv.Close)

	return srv.URL
}

func TestStaticCopyServesWhenHubIsDown(t *testing.T) {
	t.Parallel()

	files := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		v100: {Time: time.Time{}, Claims: "", Data: fetchtest.Tar(t)},
	})
	files.Grow(t)

	client := files.Client()
	client.HubURL = downHub(t)

	dir := t.TempDir()

	_, err := client.Add(context.Background(), dir, acmeLib)
	if err != nil {
		t.Fatalf("add with the hub down: %v", err)
	}

	_, err = client.Add(context.Background(), t.TempDir(), acmeLib+"@1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	files.Grow(t)

	_, err = client.Add(context.Background(), dir, acmeLib+"@1.0.0")
	if err == nil || fetch.ExitCode(err) != fetch.ExitUsage {
		t.Fatalf("want the already-added refusal after a consistency check, got %v", err)
	}
}
