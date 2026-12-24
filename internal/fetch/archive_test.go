package fetch_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
)

func TestDownloadGoesThroughHub(t *testing.T) {
	t.Parallel()

	hub := newHub(t)

	data, err := fetch.Download(context.Background(), hub.Client(), hub.Sum)
	if err != nil || !bytes.Equal(data, hub.Archive) {
		t.Fatalf("download: %v", err)
	}

	if hub.ArchiveHits.Load() != 1 {
		t.Errorf("hub archive hits = %d", hub.ArchiveHits.Load())
	}
}

func TestDownloadFallsBackToCDN(t *testing.T) {
	t.Parallel()

	hub := newHub(t)
	down := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(down.Close)

	client := hub.Client()
	client.HubURL = down.URL

	data, err := fetch.Download(context.Background(), client, hub.Sum)
	if err != nil || !bytes.Equal(data, hub.Archive) {
		t.Fatalf("fallback: %v", err)
	}
}
