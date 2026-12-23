package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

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

func TestBusyHubHoldsASearchOnlyShortly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	t.Setenv("RTLY_HUB", srv.URL)
	t.Chdir(t.TempDir())

	now, sleep, clock := time.Now(), hub.Sleep, hub.Now
	start := now
	hub.Now = func() time.Time { return now }
	hub.Sleep = func(_ context.Context, delay time.Duration) bool {
		now = now.Add(delay)

		return true
	}

	t.Cleanup(func() { hub.Sleep, hub.Now = sleep, clock })

	code, _, _ := runCLI(t, cmdSearch, "hex")
	if waited := now.Sub(start); code != exitNetwork || waited == 0 || waited > hub.ReadPatience {
		t.Fatal(code, waited)
	}
}

func TestOnlyReadingCommandsGiveUpEarly(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]bool{
		cmdSearch: true, cmdInfo: true, cmdAudit: true,
		cmdAdd: false, cmdFetch: false, cmdPublish: false,
	} {
		if readOnly([]string{name}) != want {
			t.Error(name)
		}
	}
}

func TestFetchNamesOfflineOnlyWithACachedCopy(t *testing.T) {
	updateFixture(t, 200*time.Hour, assumedClaims)

	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()

	t.Setenv("RTLY_HUB", down.URL)
	t.Setenv("RTLY_FILES", down.URL)

	code, out, errText := runCLI(t, cmdFetch)
	if code != exitNetwork {
		t.Fatal(code, out, errText)
	}

	has(t, out, "rtly fetch --offline works without the hub")
	mustRun(t, cmdFetch, flagOffline)
}
