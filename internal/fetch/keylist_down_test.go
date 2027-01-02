package fetch_test

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func countedServer(t *testing.T, tries *atomic.Int32, handle http.HandlerFunc) string {
	t.Helper()

	server := httptest.NewServer(
		http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
			tries.Add(1)
			handle(resp, req)
		}),
	)
	t.Cleanup(server.Close)

	return server.URL
}

func answers(code int) http.HandlerFunc {
	return func(resp http.ResponseWriter, _ *http.Request) {
		resp.Header().Set("Retry-After", "60")
		resp.WriteHeader(code)
	}
}

//nolint:paralleltest // SetHubWait changes a package variable
func TestKeyListsCostOneFailedTryInARun(t *testing.T) {
	restore := fetch.SetHubWait(time.Second)
	defer restore()

	const owners = 10

	specs := make([]fetch.Spec, 0, owners)
	for i := range owners {
		specs = append(
			specs,
			fetch.Spec{Owner: "github.com/o" + strconv.Itoa(i), Name: "a", Version: v100},
		)
	}

	dropped := func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
	hangs := func(_ http.ResponseWriter, req *http.Request) { <-req.Context().Done() }

	for _, down := range []struct {
		hub, files http.HandlerFunc
		name       string
		copies     int32
	}{
		{name: "drops", hub: dropped, files: dropped, copies: 1},
		{name: "hangs", hub: hangs, files: hangs, copies: 1},
		{name: "throttled", hub: answers(http.StatusTooManyRequests), files: answers(http.StatusTooManyRequests), copies: 1},
		{name: "away", hub: answers(http.StatusServiceUnavailable), files: answers(http.StatusServiceUnavailable), copies: 1},
		// A copy that answers is asked for each owner.
		{name: "hub alone", hub: answers(http.StatusServiceUnavailable), files: http.NotFound, copies: owners},
	} {
		var hubTries, copyTries atomic.Int32

		client := fetchtest.New(t, "acme", "lib", nil).Client()
		client.HubURL = countedServer(t, &hubTries, down.hub)
		client.FilesURL = countedServer(t, &copyTries, down.files)
		client.MirrorURL, client.Reuse = "", true

		client.WarmKeys(t.Context(), specs)

		// The transport sends a dropped read once more by itself.
		most := int32(1)
		if down.name == "drops" {
			most = 2
		}

		if got := hubTries.Load(); got < 1 || got > most {
			t.Errorf("%s: %d tries of the hub", down.name, got)
		}

		if got := copyTries.Load(); got < down.copies || got > down.copies*most {
			t.Errorf("%s: %d tries of the copy", down.name, got)
		}
	}
}
