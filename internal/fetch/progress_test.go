package fetch_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
)

func TestDownloadsReportProgressOnlyWhenAskedTo(t *testing.T) {
	t.Parallel()

	body := strings.Repeat("a", 2<<20)
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = resp.Write([]byte(body)) //nolint:errcheck // the test client reads it
	}))

	defer srv.Close()

	var seen bytes.Buffer

	client, err := fetch.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	got, err := client.FetchURL(context.Background(), srv.URL, fetch.MaxArchive)
	if err != nil || len(got) != len(body) || seen.Len() != 0 {
		t.Fatalf("silent get: %d bytes, err %v", len(got), err)
	}

	client.Progress = &seen

	_, err = client.FetchURL(context.Background(), srv.URL, fetch.MaxArchive)
	if err != nil || !strings.Contains(seen.String(), "Downloading") ||
		!strings.Contains(seen.String(), "%)") {
		t.Fatalf("progress %q, err %v", seen.String(), err)
	}
}
