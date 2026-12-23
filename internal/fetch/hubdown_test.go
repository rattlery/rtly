package fetch_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

type downHubCase struct {
	name, url, says string
	asked           int32
}

func downHubs(t *testing.T, asked *atomic.Int32) []downHubCase {
	t.Helper()

	serve := func(handle http.HandlerFunc) string {
		counted := func(resp http.ResponseWriter, req *http.Request) {
			asked.Add(1)
			handle(resp, req)
		}
		srv := httptest.NewServer(http.HandlerFunc(counted))
		t.Cleanup(srv.Close)

		return srv.URL
	}
	refusing := httptest.NewServer(http.NotFoundHandler())
	refusing.Close()

	hangs := func(_ http.ResponseWriter, req *http.Request) { <-req.Context().Done() }
	page := func(resp http.ResponseWriter, _ *http.Request) {
		resp.Header().Set("Content-Type", "text/html")
		resp.WriteHeader(521)
	}

	return []downHubCase{
		{name: "hangs", url: serve(hangs), says: "cannot reach the hub", asked: 1},
		{name: "refuses", url: refusing.URL, says: "cannot reach the hub", asked: 0},
		{
			name: "cloudflare page", url: serve(page),
			says: "the hub had a problem (521): try again later", asked: 1,
		},
	}
}

//nolint:paralleltest // SetSmallWait changes a package variable
func TestADownHubIsAskedOnceAndNamedRight(t *testing.T) {
	restore := fetch.SetSmallWait(2 * time.Second)
	defer restore()

	var asked atomic.Int32

	for _, down := range downHubs(t, &asked) {
		asked.Store(0)

		files := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
			v100: {Time: time.Time{}, Claims: "", Data: fetchtest.Tar(t)},
		})

		var warned bytes.Buffer

		client := files.Client()
		client.HubURL = down.url
		client.Warnings = &warned

		_, err := client.Add(context.Background(), t.TempDir(), acmeLib)
		if err != nil {
			t.Fatalf("%s: add: %v", down.name, err)
		}

		for range 2 {
			_, err = client.Package(context.Background(), acmeLib)
			if err == nil || !strings.Contains(err.Error(), down.says) {
				t.Fatalf("%s: package page: %v", down.name, err)
			}
		}

		if got := asked.Load(); got != down.asked {
			t.Errorf("%s: the hub was asked %d times", down.name, got)
		}

		if got := strings.Count(warned.String(), "could not be looked up"); got != 1 {
			t.Errorf("%s: %d warnings in %q", down.name, got, warned.String())
		}
	}
}
