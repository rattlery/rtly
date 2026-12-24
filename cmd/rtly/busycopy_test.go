package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
)

func TestAddAndFetchDoNotWaitTwiceForABusyHub(t *testing.T) { //nolint:paralleltest // t.Setenv
	for _, busy := range []struct {
		at     string
		status int
		most   time.Duration
	}{
		{at: "/v0/archive/", status: http.StatusServiceUnavailable, most: 5 * time.Second},
		{at: "/", status: http.StatusServiceUnavailable, most: hub.RetryBudget},
		{at: "/v0/archive/", status: http.StatusTooManyRequests, most: hub.RetryBudget},
	} {
		served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{ver100: {
			Time: time.Time{}, Claims: "", Data: fetchtest.Tar(t),
		}})
		served.Advisories = noAdvisories
		runHub(t, served)
		clock := busyFor(t, served, "/never", "0", 0)
		inner := served.Server.Config.Handler
		front := httptest.NewServer(http.HandlerFunc(
			func(resp http.ResponseWriter, req *http.Request) {
				if strings.HasPrefix(req.URL.Path, busy.at) {
					resp.Header().Set("Retry-After", "40")
					resp.WriteHeader(busy.status)

					return
				}

				inner.ServeHTTP(resp, req)
			},
		))
		t.Cleanup(front.Close)
		t.Setenv("RTLY_HUB", front.URL)
		t.Setenv("RTLY_FILES", served.Server.URL)

		for _, args := range [][]string{{cmdAdd, libName}, {cmdFetch}} {
			t.Setenv("RTLY_CACHE", t.TempDir())

			start := hub.Now()

			mustRun(t, args...)

			waited := clock.time().Sub(start)
			t.Logf("%s, %d under %s: waited %s", args[0], busy.status, busy.at, waited)

			if waited > busy.most {
				t.Errorf("%s, %d under %s: waited %s", args[0], busy.status, busy.at, waited)
			}
		}
	}
}
