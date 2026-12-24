package fetch_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
)

func TestAddHungHubTimesOut(t *testing.T) { //nolint:paralleltest // shortens a package timeout
	restore := fetch.SetSmallWait(100 * time.Millisecond)
	defer restore()

	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		<-release
	}))

	defer srv.Close()
	defer close(release)

	_, err := fetch.Add(context.Background(), srv.URL, t.TempDir(), "github.com/foo/bar")
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("err = %v", err)
	}
}
