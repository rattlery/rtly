package fetch_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
)

// busyAddWaits adds with a hub that is busy for the paths under at, and a healthy static copy.
func busyAddWaits(t *testing.T, status int, after string, refused ...string) time.Duration {
	t.Helper()

	files := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		v100: {Time: time.Time{}, Claims: "", Data: fetchtest.Tar(t)},
	})
	inner := files.Server.Config.Handler

	var asked atomic.Int32

	busy := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if !slices.ContainsFunc(refused, func(prefix string) bool {
			return strings.HasPrefix(req.URL.Path, prefix)
		}) {
			inner.ServeHTTP(resp, req)

			return
		}

		asked.Add(1)
		resp.Header().Set("Retry-After", after)
		resp.WriteHeader(status)
	}))
	t.Cleanup(busy.Close)

	client := files.Client()
	client.HubURL = busy.URL

	start := hub.Now()

	_, err := client.Add(context.Background(), t.TempDir(), acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	waited := hub.Now().Sub(start)
	t.Logf("%d with Retry-After %s: waited %s in %d requests", status, after, waited, asked.Load())

	return waited
}

//nolint:paralleltest // reads the shared fake clock
func TestAnUnavailableHubSendsToTheStaticCopyAtOnce(t *testing.T) {
	for _, at := range [][]string{{"/v0/archive/"}, {"/index/", "/log/", "/v0/"}} {
		waited := busyAddWaits(t, http.StatusServiceUnavailable, "40", at...)
		if at[0] == "/v0/archive/" && waited > 30*time.Second {
			t.Errorf("%v: waited %s", at, waited)
		}
	}
}

//nolint:paralleltest // reads the shared fake clock
func TestOneArchiveSharesOneWaitForABusyHub(t *testing.T) {
	waited := busyAddWaits(t, http.StatusTooManyRequests, "40", "/v0/archive/")
	if waited > hub.RetryBudget+5*time.Second {
		t.Errorf("waited %s", waited)
	}
}
