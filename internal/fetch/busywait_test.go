package fetch_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
)

// busyFirst refuses every request until wait has passed on the shared clock.
func busyFirst(t *testing.T, inner http.Handler, status int, wait time.Duration) string {
	t.Helper()

	until := hub.Now().Add(wait)
	front := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if hub.Now().Before(until) {
			resp.Header().Set("Retry-After", "30")
			resp.WriteHeader(status)

			return
		}

		inner.ServeHTTP(resp, req)
	}))
	t.Cleanup(front.Close)

	return front.URL
}

//nolint:paralleltest // reads the shared fake clock
func TestALookupRidesOutABusyHub(t *testing.T) {
	files := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: fetchtest.Tar(t)})

	for _, status := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		client := files.Client()
		client.HubURL = busyFirst(t, files.Server.Config.Handler, status, 40*time.Second)

		_, _, err := client.Notices(context.Background(), acmeLib, v100)
		if err != nil {
			t.Errorf("%d: %v", status, err)
		}
	}
}

//nolint:paralleltest // reads the shared fake clock
func TestMinTierReCheckedRidesOutABusyHub(t *testing.T) {
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		site := recheckedSite(t)
		site.hub.Verdict = checkerSigned(t, site.checker, verdictLine(t, v100, site.hub.Sum, true))

		client := site.client(t)
		client.HubURL = busyFirst(t, site.hub.Server.Config.Handler, status, 40*time.Second)

		err := add(t, client, floorDir(t, "re-checked"))
		if err != nil {
			t.Errorf("%d: exit %d: %v", status, fetch.ExitCode(err), err)
		}
	}
}
