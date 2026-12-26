package hub_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/hub"
)

type notes struct {
	lines []string
	mu    sync.Mutex
}

func (n *notes) add(line string) {
	n.mu.Lock()
	defer n.mu.Unlock()

	n.lines = append(n.lines, line)
}

func (n *notes) has(part string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()

	return slices.ContainsFunc(n.lines, func(line string) bool {
		return strings.Contains(line, part)
	})
}

func drain(t *testing.T, body io.Reader) {
	t.Helper()

	_, err := io.Copy(io.Discard, body)
	if err != nil {
		t.Error(err)
	}
}

func hanging(t *testing.T) *httptest.Server {
	t.Helper()

	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		drain(t, req.Body)

		<-release
	}))

	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })

	return srv
}

func lost(t *testing.T, err error, want string) *hub.NetworkError {
	t.Helper()

	var network *hub.NetworkError
	if !errors.As(err, &network) || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v", err)
	}

	return network
}

func TestHangingPublishSaysItMayHaveArrived(t *testing.T) {
	t.Parallel()

	client := &hub.Client{
		Base: hanging(t).URL, HTTP: http.DefaultClient,
		Quiet: time.Minute, Answer: 300 * time.Millisecond,
	}

	_, err := client.Publish(context.Background(), "p", []byte("a"), []byte("c"), "")
	if !lost(t, err, "the publish may have arrived").MayHaveArrived {
		t.Error("not marked as possibly arrived")
	}
}

func TestHungYankMayHaveChanged(t *testing.T) { //nolint:paralleltest // shortens a package timeout
	t.Cleanup(hub.SetCallWait(2 * time.Second))

	client := &hub.Client{Base: hanging(t).URL, HTTP: http.DefaultClient}

	_, err := client.Yank(context.Background(), "p", "a/b", "1.0.0", "")
	if !lost(t, err, "the change may have been made").MayHaveArrived {
		t.Error("not marked as possibly arrived")
	}
}

func TestASlowWriteSaysWhatItWaitsFor(t *testing.T) {
	t.Parallel()

	for path, write := range map[string]func(*hub.Client) (hub.Published, error){
		"publish": publish,
		"yank": func(client *hub.Client) (hub.Published, error) {
			return client.Yank(t.Context(), "p", name, "1.0.0", "")
		},
	} {
		seen := make(chan struct{})
		said := sync.OnceFunc(func() { close(seen) })
		client := answering(t, func(resp http.ResponseWriter, req *http.Request) {
			drain(t, req.Body)

			select {
			case <-seen:
				say(t, resp, http.StatusOK, published)
			case <-req.Context().Done():
			}
		})
		client.NoteAfter = time.Millisecond
		client.Note = func(line string) {
			if strings.HasPrefix(line, "Waiting for ") {
				said()
			}
		}

		_, err := write(client)
		if err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestUnsentPublishSaysNothingWasPublished(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()

	client := &hub.Client{Base: srv.URL, HTTP: http.DefaultClient}

	_, err := client.Publish(context.Background(), "p", []byte("a"), []byte("c"), "")
	if lost(t, err, "Nothing was sent, so nothing was published").MayHaveArrived {
		t.Error("marked as possibly arrived")
	}
}

func TestSlowUploadIsNotCut(t *testing.T) { //nolint:paralleltest // shortens a package timeout
	const (
		step = 100 * time.Millisecond
		size = 40 << 20
	)

	t.Cleanup(hub.SetCallWait(step))

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		for {
			_, err := io.CopyN(io.Discard, req.Body, 1<<20)
			if err != nil {
				break
			}

			time.Sleep(step)
		}

		_, err := resp.Write([]byte(`{"name":"x/y","version":"1.0.0"}`))
		if err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()

	var said notes

	client := &hub.Client{
		Base: srv.URL, HTTP: http.DefaultClient, Note: said.add,
		NoteAfter: step, Quiet: 20 * step,
	}
	start := time.Now()

	got, err := client.Publish(context.Background(), "p", make([]byte, size), []byte("c"), "")
	if err != nil || got.Name != name {
		t.Fatalf("%v %v", got, err)
	}

	if took := time.Since(start); took <= client.Quiet {
		t.Errorf("took %v, not longer than the quiet limit", took)
	}

	if !said.has("Still uploading 42 MB") {
		t.Errorf("notes %q", said.lines)
	}
}

func TestOnlyTheHubSaysNothingWasPublished(t *testing.T) {
	t.Parallel()

	const own = `{"error":"DISK_LOW","message":"the disk is full"}`

	for name, test := range map[string]struct {
		body    string
		status  int
		arrived bool
	}{
		"bad gateway":   {"", http.StatusBadGateway, true},
		"gateway time":  {"<html></html>", http.StatusGatewayTimeout, true},
		"portal page":   {"<html></html>", http.StatusOK, true},
		"the hub's own": {own, http.StatusInsufficientStorage, false},
	} {
		var calls atomic.Int32

		srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			resp.WriteHeader(test.status)

			_, err := resp.Write([]byte(test.body))
			if err != nil {
				t.Error(err)
			}
		}))
		client := &hub.Client{Base: srv.URL, HTTP: http.DefaultClient}

		_, err := client.Publish(context.Background(), "p", []byte("a"), []byte("c"), "")

		srv.Close()

		var network *hub.NetworkError
		if !errors.As(err, &network) || network.MayHaveArrived != test.arrived ||
			calls.Load() != 1 ||
			strings.Contains(err.Error(), "may have arrived") != test.arrived ||
			strings.Contains(err.Error(), "Nothing was published") == test.arrived {
			t.Errorf("%s: %d calls, %v", name, calls.Load(), err)
		}
	}
}

func answering(t *testing.T, handle http.HandlerFunc) *hub.Client {
	t.Helper()

	srv := httptest.NewServer(handle)
	t.Cleanup(srv.Close)

	return &hub.Client{Base: srv.URL, HTTP: http.DefaultClient}
}

func say(t *testing.T, resp http.ResponseWriter, status int, body string) {
	t.Helper()
	resp.WriteHeader(status)

	_, err := resp.Write([]byte(body))
	if err != nil {
		t.Error(err)
	}
}

const (
	name      = "x/y"
	published = `{"name":"x/y","version":"1.0.0"}`
)

func publish(client *hub.Client) (hub.Published, error) {
	return client.Publish( //nolint:wrapcheck // the tests read the error as it is
		context.Background(), "p", []byte("a"), []byte("c"), "")
}

func TestProxyJSONIsNotTheHubsWord(t *testing.T) {
	t.Parallel()

	client := answering(t, func(resp http.ResponseWriter, req *http.Request) {
		drain(t, req.Body)
		say(t, resp, http.StatusGatewayTimeout, `{"status":504,"error":"Gateway Timeout"}`)
	})

	_, err := publish(client)
	if !lost(t, err, "the publish may have arrived").MayHaveArrived {
		t.Error("not marked as possibly arrived")
	}
}

func TestSentUploadWaitsForTheAnswer(t *testing.T) {
	t.Parallel()

	client := answering(t, func(resp http.ResponseWriter, req *http.Request) {
		drain(t, req.Body)
		time.Sleep(1500 * time.Millisecond)
		say(t, resp, http.StatusOK, published)
	})
	client.Quiet, client.Answer = time.Second, time.Minute

	got, err := publish(client)
	if err != nil || got.Name != name {
		t.Fatal(got, err)
	}
}

func TestBare503IsTriedAgain(t *testing.T) { //nolint:paralleltest // shortens package retry timing
	before := hub.Sleep
	hub.Sleep = func(context.Context, time.Duration) bool { return true }

	t.Cleanup(func() { hub.Sleep = before })

	var calls atomic.Int32

	client := answering(t, func(resp http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			say(t, resp, http.StatusServiceUnavailable, "")

			return
		}

		say(t, resp, http.StatusOK, published)
	})

	got, err := publish(client)
	if err != nil || got.Name != name || calls.Load() != 2 {
		t.Fatal(got, err, calls.Load())
	}

	hub.Sleep = func(context.Context, time.Duration) bool { return false }

	calls.Store(0)

	_, err = publish(client)
	if !lost(t, err, "the publish may have arrived").MayHaveArrived {
		t.Error("not marked as possibly arrived")
	}
}

//nolint:paralleltest // package retry timing
func TestAConflictAfterABare503MayBeItsOwn(t *testing.T) {
	before := hub.Sleep
	hub.Sleep = func(context.Context, time.Duration) bool { return true }

	t.Cleanup(func() { hub.Sleep = before })

	var calls atomic.Int32

	client := answering(t, func(resp http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			say(t, resp, http.StatusServiceUnavailable, "")

			return
		}

		say(t, resp, http.StatusConflict, `{"error":"CONFLICT","message":"already yanked"}`)
	})

	_, err := client.Yank(t.Context(), "p", name, "1.0.0", "")
	if !lost(t, err, "the change may have been made").MayHaveArrived {
		t.Error("not marked as possibly arrived")
	}

	_, err = client.Yank(t.Context(), "p", name, "1.0.0", "")
	if err == nil || !strings.Contains(err.Error(), "already yanked") {
		t.Errorf("a plain conflict is not said: %v", err)
	}
}

func TestForeignSuccessIsNotPublished(t *testing.T) {
	t.Parallel()

	client := answering(t, func(resp http.ResponseWriter, _ *http.Request) {
		say(t, resp, http.StatusOK, `{"status":"ok"}`)
	})

	_, err := publish(client)
	if !lost(t, err, "not from the hub").MayHaveArrived {
		t.Error("not marked as possibly arrived")
	}
}
