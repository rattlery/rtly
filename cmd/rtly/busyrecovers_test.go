package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAuditAndUpdateRideOutABusyHubBesideAHealthyCopy(
	t *testing.T,
) { //nolint:paralleltest // t.Chdir
	served := settleHub(t)
	mustRun(t, cmdAdd, leafName+"@"+ver100)

	clock := busyFor(t, served, "/never", "0", 0)
	inner := served.Server.Config.Handler

	for _, status := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		for _, args := range [][]string{{cmdAudit}, {cmdUpdate, flagDryRun}, {cmdSearch, "leaf"}} {
			t.Setenv("RTLY_CACHE", t.TempDir())

			until := clock.time().Add(40 * time.Second)
			front := httptest.NewServer(http.HandlerFunc(
				func(resp http.ResponseWriter, req *http.Request) {
					if clock.time().Before(until) {
						resp.Header().Set("Retry-After", "30")
						resp.WriteHeader(status)

						return
					}

					inner.ServeHTTP(resp, req)
				},
			))
			t.Cleanup(front.Close)
			t.Setenv("RTLY_HUB", front.URL)

			mustRun(t, args...)
		}
	}
}
