package hub_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
)

func TestPublishSendsTheFolder(t *testing.T) {
	t.Parallel()

	sent := make(chan string, 2)

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		sent <- req.FormValue("folder")

		_, err := resp.Write([]byte(`{"name":"a/b","version":"1.0.0"}`))
		if err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)

	client := &hub.Client{Base: srv.URL, HTTP: srv.Client()}

	for _, want := range []string{"libs/hex", ""} {
		_, err := client.Publish(
			context.Background(), "pass", []byte("tgz"), []byte("{}"), "", want,
		)
		if err != nil {
			t.Fatal(err)
		}

		if got := <-sent; got != want {
			t.Errorf("folder %q, want %q", got, want)
		}
	}
}
