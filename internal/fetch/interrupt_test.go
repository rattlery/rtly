package fetch_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
)

type cancelsLikeHTTP2 struct{}

func (cancelsLikeHTTP2) RoundTrip(req *http.Request) (*http.Response, error) {
	<-req.Context().Done()

	return nil, context.Canceled
}

//nolint:paralleltest // it changes a wait of the package
func TestATimeLimitIsNotCalledTheUsersStop(
	t *testing.T,
) {
	restore := fetch.SetSmallWait(200 * time.Millisecond)
	defer restore()

	client, err := fetch.New("https://hub.test")
	if err != nil {
		t.Fatal(err)
	}

	//nolint:exhaustruct_v5 // the rest is the default
	client.HTTP, client.CacheDir = &http.Client{
		Transport: cancelsLikeHTTP2{},
	}, t.TempDir()

	_, err = client.Search(context.Background(), "uuid", 1)
	if err == nil || !strings.Contains(err.Error(), "timed out after 200ms") ||
		strings.Contains(err.Error(), "you stopped it") {
		t.Errorf("err = %v", err)
	}
}
