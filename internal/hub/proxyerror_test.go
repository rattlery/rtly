package hub_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
)

func TestAProxyErrorOnAChangeSaysItMayHaveBeenMade(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.WriteHeader(http.StatusGatewayTimeout)
	}))
	t.Cleanup(srv.Close)

	client := &hub.Client{Base: srv.URL, HTTP: srv.Client()}

	_, err := client.Yank(context.Background(), "p", "github.com/a/b", "1.0.0", "")
	if !lost(t, err, "the change may have been made").MayHaveArrived {
		t.Error("not marked as possibly arrived")
	}
}
