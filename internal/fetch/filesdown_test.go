package fetch_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestARefusedFileServerIsNamedAsOne(t *testing.T) {
	t.Parallel()

	served := fetchtest.NewWith(t, "acme", "lib", nil)
	client := served.Client()
	client.CacheDir = t.TempDir()

	refused := func() string {
		srv := httptest.NewServer(http.NotFoundHandler())
		srv.Close()

		return srv.URL
	}
	client.HubURL, client.FilesURL = refused(), refused()

	_, err := fetch.Download(context.Background(), client, strings.Repeat("0", 64))
	if !errors.Is(err, fetch.ErrNetwork) || !strings.Contains(err.Error(), "RTLY_FILES") ||
		strings.Contains(err.Error(), "the hub") {
		t.Fatal(err)
	}
}
