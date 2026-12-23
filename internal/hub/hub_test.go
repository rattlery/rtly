package hub_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
)

func reply(t *testing.T, resp http.ResponseWriter, body string) {
	t.Helper()

	_, err := io.WriteString(resp, body)
	if err != nil {
		t.Error(err)
	}
}

func publishHandler(t *testing.T) http.HandlerFunc {
	t.Helper()

	return func(resp http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer pass1" || req.URL.Path != "/v0/publish" {
			http.Error(resp, `{"error":"no"}`, http.StatusUnauthorized)

			return
		}

		req.Body = http.MaxBytesReader(resp, req.Body, 1<<20)

		err := req.ParseMultipartForm(1 << 20) //nolint:gosec // bounded just above
		if err != nil {
			t.Error(err)

			return
		}

		file, _, err := req.FormFile("archive")
		if err != nil {
			t.Error(err)

			return
		}

		body, err := io.ReadAll(file)
		if err != nil || string(body) != "tgz" || req.FormValue("claims") != "{}" {
			t.Errorf("body %q claims %q err %v", body, req.FormValue("claims"), err)
		}

		reply(t, resp, `{"name":"a/b","version":"1.0.0","sha256":"abc","index":7,"url":"u"}`)
	}
}

func TestPublish(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(publishHandler(t))
	defer srv.Close()

	client := &hub.Client{Base: srv.URL, HTTP: srv.Client()}

	got, err := client.Publish(context.Background(), "pass1", []byte("tgz"), []byte("{}"), "")
	if err != nil || got.Index != 7 || got.Name != "a/b" {
		t.Fatalf("got %+v err %v", got, err)
	}

	_, err = client.Publish(context.Background(), "bad", nil, nil, "")

	var refused *hub.RefusedError
	if !errors.As(err, &refused) || refused.Message != "no" ||
		refused.Status != http.StatusUnauthorized {
		t.Errorf("err = %v", err)
	}
}

func TestPublishTooLargeIsNamed(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.WriteHeader(http.StatusRequestEntityTooLarge)
	}))
	defer srv.Close()

	client := &hub.Client{Base: srv.URL, HTTP: srv.Client()}

	_, err := client.Publish(context.Background(), "pass1", []byte("tgz"), []byte("{}"), "")

	var refused *hub.RefusedError
	if !errors.As(err, &refused) || refused.Status != http.StatusRequestEntityTooLarge ||
		!strings.Contains(refused.Message, "too large") {
		t.Errorf("err = %v", err)
	}
}

func TestPublishRefusesAnOversizedBodyBeforeSending(t *testing.T) {
	t.Parallel()

	var sent atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		sent.Add(1)
	}))
	defer srv.Close()

	client := &hub.Client{Base: srv.URL, HTTP: srv.Client()}
	archive := make([]byte, 100_000_000)

	_, err := client.Publish(context.Background(), "pass1", archive, []byte("{}"), "")

	var refused *hub.RefusedError
	if !errors.As(err, &refused) || !strings.Contains(refused.Message, "too large") ||
		sent.Load() != 0 {
		t.Errorf("err = %v, %d requests", err, sent.Load())
	}
}

func TestYank(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer pass1" || req.Method != http.MethodPost {
			http.Error(resp, `{"error":"no"}`, http.StatusUnauthorized)

			return
		}

		reply(t, resp, `{"name":"a/b","version":"1.0.0","index":3,"yanked":true}`)
	}))
	defer srv.Close()

	client := &hub.Client{Base: srv.URL, HTTP: srv.Client()}

	got, err := client.Yank(context.Background(), "pass1", "a/b", "1.0.0", "")
	if err != nil || got.Index != 3 {
		t.Fatalf("got %+v err %v", got, err)
	}

	_, err = client.Unyank(context.Background(), "bad", "a/b", "1.0.0")

	var refused *hub.RefusedError
	if !errors.As(err, &refused) || refused.Status != http.StatusUnauthorized {
		t.Errorf("err = %v", err)
	}
}

func TestNetworkError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.NotFoundHandler())
	base := srv.URL
	srv.Close()

	_, err := (&hub.Client{Base: base, HTTP: http.DefaultClient}).Config(context.Background())

	_, ok := errors.AsType[*hub.NetworkError](err)
	if !ok {
		t.Errorf("err = %v", err)
	}
}

func TestEnvURL(t *testing.T) {
	t.Setenv("RTLY_HUB", "http://localhost:1/")

	if got := hub.New().Base; got != "http://localhost:1" {
		t.Errorf("base = %q", got)
	}
}

func TestUnreachableNamesTheProxy(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://proxy.example:3128")

	got := hub.Unreachable("https://api.rattlery.dev", context.DeadlineExceeded).Error()
	if !strings.Contains(got, "and the proxy in HTTPS_PROXY") {
		t.Fatal(got)
	}
}
