package hub_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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

	if strings.Count(out.String(), "\n") != 2 {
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

	for after, want := range map[string]time.Duration{"0": time.Second, "9223372037": 30 * time.Second} {
		if !hub.Backoff(context.Background(), hub.Now(), 0, after) || waited != want {
			t.Errorf("Retry-After %s waited %s", after, waited)
		}
	}
}
