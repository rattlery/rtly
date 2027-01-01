package main

import (
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestAuditAsksForClaimsBesideThePackagePages(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := settleHub(t)
	served.AddReleases(t, "github.com/acme/weak", releasesOf(
		map[string][]byte{ver100: fetchtest.TarManifest(t, "module w\n", "{}")},
	))
	mustRun(t, cmdAdd, "github.com/acme/weak@1.0.0")

	const page = "/v0/packages/github.com/acme/weak"

	var (
		once    sync.Once
		claimed = make(chan struct{})
		late    atomic.Bool
	)

	under := served.Server.Config.Handler
	served.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			switch req.URL.Path {
			case page + "/" + ver100:
				once.Do(func() { close(claimed) })
			case page:
				select {
				case <-claimed:
				case <-time.After(5 * time.Second):
					late.Store(true)
				}
			default:
			}

			under.ServeHTTP(resp, req)
		},
	)

	code, out, errText := runCLI(t, cmdAudit)
	if code != exitOK || late.Load() {
		t.Fatalf("code %d, claims late %v, out %q, err %q", code, late.Load(), out, errText)
	}
}
