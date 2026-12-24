package fetch_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
)

//nolint:paralleltest // reads the shared fake clock
func TestNeededLookupsGiveABusyHubTwentySecondsInAll(t *testing.T) {
	files := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: fetchtest.Tar(t)})

	for _, status := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		client := files.Client()
		client.HubURL, _ = refusing(
			t, files.Server.Config.Handler, status, "/v0/packages/", "/v0/packages/",
		)

		start := hub.Now()

		for range 3 {
			_, _, err := client.Notices(context.Background(), acmeLib, v100)
			if err == nil {
				t.Fatalf("%d: no error", status)
			}
		}

		if waited := hub.Now().Sub(start); waited > 20*time.Second {
			t.Errorf("%d: waited %s", status, waited)
		}
	}
}
