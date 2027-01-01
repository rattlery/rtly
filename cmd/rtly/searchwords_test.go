package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
)

func TestSearchSaysWhenOnlySomeWordsMatched(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		_, err := io.WriteString(resp, `{"any_word":true,"total":1,"packages":[`+
			`{"owner":"rattlery","name":"sqlite","latest":"0.1.0","tier":"proved"}]}`)
		if err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()

	t.Setenv("RTLY_HUB", srv.URL)
	t.Chdir(t.TempDir())

	has(t, mustRun(t, cmdSearch, "read", "toml"), "No package has every word")
	has(t, mustRun(t, cmdSearch, "read", "toml", flagJSON),
		`"any_word": true`, `"package": "github.com/rattlery/sqlite"`, `"name": "sqlite"`)
}

const noMatches = `{"total":0,"packages":[]}`

type busyHub struct {
	now   time.Time
	until time.Time
	after string
	at    string
	lock  sync.Mutex
}

// busyFor answers 429 for the paths that hold at, until wait has passed on a clock that only waits move.
func busyFor(t *testing.T, served *fetchtest.Hub, at, after string, wait time.Duration) *busyHub {
	t.Helper()

	start := time.Now()
	busy := &busyHub{
		now: start, until: start.Add(wait), after: after, at: at, lock: sync.Mutex{},
	}
	inner, sleep, clock, out := served.Server.Config.Handler, hub.Sleep, hub.Now, hub.RetryOut

	served.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			switch {
			case strings.Contains(req.URL.Path, busy.at) && busy.time().Before(busy.until):
				resp.Header().Set("Retry-After", busy.after)
				resp.WriteHeader(http.StatusTooManyRequests)
			case req.URL.Path == searchPath:
				_, _ = io.WriteString(resp, noMatches) //nolint:errcheck // test server
			default:
				inner.ServeHTTP(resp, req)
			}
		},
	)
	hub.RetryOut, hub.Now = io.Discard, busy.time
	hub.Sleep = func(_ context.Context, delay time.Duration) bool {
		busy.lock.Lock()
		defer busy.lock.Unlock()

		busy.now = busy.now.Add(delay)

		return true
	}

	t.Cleanup(func() {
		served.Server.Config.Handler = inner
		hub.Sleep, hub.Now, hub.RetryOut = sleep, clock, out
	})

	return busy
}

func (b *busyHub) time() time.Time {
	b.lock.Lock()
	defer b.lock.Unlock()

	return b.now
}

func TestAuditSearchAndDiffWaitOutABusyHub(t *testing.T) {
	served := settleHub(t)
	mustRun(t, cmdAdd, leafName+"@"+ver100)

	for _, args := range [][]string{
		{cmdAudit}, {cmdSearch, "leaf"}, {cmdDiff, leafName, ver100, ver110}, {cmdUpdate, flagDryRun},
	} {
		for _, after := range []string{"2", "30"} {
			t.Run(args[0]+" "+after, func(t *testing.T) {
				t.Setenv("RTLY_CACHE", t.TempDir())

				busy := busyFor(t, served, "/", after, 40*time.Second)
				mustRun(t, args...)

				if busy.time().Before(busy.until) {
					t.Error("the hub was never busy")
				}
			})
		}
	}
}

func TestAuditChecksContractsAfterALateBusyReply(t *testing.T) {
	served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{ver100: {
		Time: time.Time{}, Data: fetchtest.Tar(t), Claims: `{"properties":[]}`,
	}})
	served.Advisories = noAdvisories
	runHub(t, served)
	mustRun(t, cmdAdd, libName)

	for wait, checked := range map[time.Duration]bool{30 * time.Second: true, time.Hour: false} {
		t.Run(wait.String(), func(t *testing.T) {
			t.Setenv("RTLY_CACHE", t.TempDir())
			busyFor(t, served, "/lib/"+ver100, "2", wait)

			out := mustRun(t, cmdAudit)
			if strings.Contains(out, "Warning: "+libName+"@"+ver100+": "+claimsUnread) == checked {
				t.Error(out)
			}
		})
	}
}

func TestFetchNamesOfflineOnlyWithACachedCopy(t *testing.T) {
	updateFixture(t, 200*time.Hour, assumedClaims)

	t.Setenv("RTLY_HUB", fetchtest.Refused)
	t.Setenv("RTLY_FILES", fetchtest.Refused)

	code, out, errText := runCLI(t, cmdFetch)
	if code != exitNetwork {
		t.Fatal(code, out, errText)
	}

	has(t, errText, "cannot reach")
	has(t, errText, "rtly fetch --offline works without the hub")

	if strings.Index(errText, "cannot reach") > strings.Index(errText, "works without the hub") {
		t.Fatal(out, errText)
	}

	_, _, errText = runCLI(t, cmdVerify)
	has(t, errText, "cannot reach")

	if strings.Contains(errText, "log: ") || strings.Contains(errText, "download: ") {
		t.Error(errText)
	}

	mustRun(t, cmdFetch, flagOffline)
}
