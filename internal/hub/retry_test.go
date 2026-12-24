package hub_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/hub"
)

func TestBusyHubIsRetried(t *testing.T) { //nolint:paralleltest // shortens package retry timing
	hub.RetryBase = time.Millisecond

	var out bytes.Buffer

	hub.RetryOut = &out

	var calls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) <= 2 {
			resp.Header().Set("Retry-After", "0")
			resp.WriteHeader(http.StatusTooManyRequests)

			return
		}

		resp.Header().Set("Content-Type", "application/json")

		_, err := resp.Write([]byte(`{"a":"b"}`))
		if err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()

	client := &hub.Client{Base: srv.URL, HTTP: http.DefaultClient}

	cfg, err := client.Config(context.Background())
	if err != nil || cfg["a"] != "b" || calls.Load() != 3 {
		t.Fatalf("cfg=%v err=%v calls=%d", cfg, err, calls.Load())
	}

	if strings.Count(out.String(), "\n") != 1 {
		t.Errorf("lines = %q", out.String())
	}
}

func TestAlwaysBusyGivesUp(t *testing.T) { //nolint:paralleltest // shortens package retry timing
	hub.RetryBase = time.Millisecond
	hub.RetryBudget = 50 * time.Millisecond
	hub.RetryOut = new(bytes.Buffer)

	var calls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		resp.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	client := &hub.Client{Base: srv.URL, HTTP: http.DefaultClient}

	_, err := client.Config(context.Background())
	if err == nil || !strings.Contains(err.Error(), "busy") || calls.Load() < 2 {
		t.Errorf("err=%v calls=%d", err, calls.Load())
	}
}

func TestPublishBusy(t *testing.T) { //nolint:paralleltest // shortens package retry timing
	hub.RetryBase = time.Millisecond
	hub.RetryBudget = 2 * time.Minute

	var out bytes.Buffer

	hub.RetryOut = &out

	var calls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.Header().Set("Content-Type", "application/json")

		body := `{"name":"a/b","version":"1.0.0"}`

		if calls.Add(1) == 1 {
			resp.Header().Set("Retry-After", "0")
			resp.WriteHeader(http.StatusServiceUnavailable)

			body = `{"error":"BUSY","message":"too many uploads at once"}`
		}

		_, err := resp.Write([]byte(body))
		if err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()

	client := &hub.Client{Base: srv.URL, HTTP: http.DefaultClient}

	got, err := client.Publish(context.Background(), "pass", []byte("tgz"), []byte("{}"), "")
	if err != nil || got.Name != "a/b" || calls.Load() != 2 ||
		strings.Count(out.String(), "\n") != 1 {
		t.Fatalf("got=%+v err=%v calls=%d out=%q", got, err, calls.Load(), out.String())
	}
}

func TestRetryAfterIsBounded(t *testing.T) { //nolint:paralleltest // package retry timing
	hub.RetryBudget = 2 * time.Minute
	hub.RetryOut = io.Discard

	var waited time.Duration

	before := hub.Sleep
	hub.Sleep = func(_ context.Context, delay time.Duration) bool {
		waited = delay

		return true
	}

	defer func() { hub.Sleep = before }()

	for after, want := range map[string]time.Duration{"0": time.Second, "45": 45 * time.Second} {
		if !hub.Backoff(context.Background(), hub.Now(), 0, after) || waited != want {
			t.Errorf("Retry-After %s waited %s", after, waited)
		}
	}

	for _, after := range []string{"3600", "9223372037"} {
		waited = 0
		if hub.Backoff(context.Background(), hub.Now(), 0, after) || waited != 0 {
			t.Errorf("Retry-After %s: tried again after %s", after, waited)
		}
	}
}

func TestBusyLineCountsUpInPlace(t *testing.T) { //nolint:paralleltest // package retry timing
	hub.RetryBudget = 2 * time.Minute

	var out bytes.Buffer

	hub.RetryOut = &out

	now := time.Unix(0, 0)
	clock, pause, console := hub.Now, hub.Sleep, hub.Terminal
	hub.Now = func() time.Time { return now }
	hub.Terminal = func(io.Writer) bool { return true }
	hub.Sleep = func(_ context.Context, delay time.Duration) bool {
		now = now.Add(delay)

		return true
	}

	defer func() { hub.Now, hub.Sleep, hub.Terminal = clock, pause, console }()

	if !hub.Backoff(context.Background(), now, 0, "3") {
		t.Fatal("gave up")
	}

	got := out.String()
	if strings.Contains(got, "\n") || !strings.Contains(got, "retrying, 2 s so far") ||
		!strings.HasSuffix(got, "\r\x1b[2K") || hub.Waiting() {
		t.Errorf("out %q", got)
	}
}

func TestWaitsAtTheSameTimeSayBusyOnce(t *testing.T) { //nolint:paralleltest // package retry timing
	hub.RetryBudget = 2 * time.Minute

	var (
		out   bytes.Buffer
		group sync.WaitGroup
		ready atomic.Int32
	)

	pause, console, stderr := hub.Sleep, hub.Terminal, hub.RetryOut
	hub.RetryOut = &out
	hub.Terminal = func(io.Writer) bool { return false }
	hub.Sleep = func(context.Context, time.Duration) bool {
		ready.Add(1)

		for ready.Load() < 8 {
			time.Sleep(time.Millisecond)
		}

		return true
	}

	defer func() { hub.Sleep, hub.Terminal, hub.RetryOut = pause, console, stderr }()

	for range 8 {
		group.Go(func() { hub.Backoff(context.Background(), hub.Now(), 0, "3") })
	}

	group.Wait()

	if got := out.String(); got != "the hub is busy: retrying\n" || hub.Waiting() {
		t.Errorf("out %q", got)
	}
}

func TestLongWaitNamesTheTimeToComeBack(t *testing.T) {
	t.Parallel()

	got := hub.ComeBack(hub.ServerProblem(http.StatusServiceUnavailable), "3600")
	if got != "the hub had a problem (503): try again in 60 minutes" {
		t.Errorf("got %q", got)
	}

	if got = hub.BusyMessage("3600"); got != "the hub is busy (429): try again in 60 minutes" {
		t.Errorf("got %q", got)
	}
}
