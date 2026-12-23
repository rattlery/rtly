package hub_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
)

func TestAnErrorPageIsAHubProblem(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.Header().Set("Content-Type", "text/html")
		resp.WriteHeader(522)
	}))
	t.Cleanup(srv.Close)

	client := &hub.Client{Base: srv.URL, HTTP: srv.Client()}

	_, err := client.Config(context.Background())
	if err == nil || err.Error() != "the hub had a problem (522): try again later" {
		t.Fatal(err)
	}
}
