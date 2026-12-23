package hub_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/hub"
)

func TestHungHubTimesOut(t *testing.T) { //nolint:paralleltest // shortens a package timeout
	t.Cleanup(hub.SetCallWait(100 * time.Millisecond))

	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		<-release
	}))

	defer srv.Close()
	defer close(release)

	client := &hub.Client{Base: srv.URL, HTTP: http.DefaultClient}

	_, err := client.Config(context.Background())
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("err = %v", err)
	}
}

func TestCheck(t *testing.T) {
	t.Parallel()

	good := map[string]string{
		"":                      hub.DefaultURL,
		"https://x.example/":    "https://x.example",
		"http://127.0.0.1:8080": "http://127.0.0.1:8080",
		"http://localhost:1/":   "http://localhost:1",
	}

	for in, want := range good {
		got, err := hub.Check(in)
		if err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}

	for _, in := range []string{"x.example", "http://x.example", "http://127.0.0.1.evil.com", "file:///x"} {
		_, err := hub.Check(in)
		if err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}
