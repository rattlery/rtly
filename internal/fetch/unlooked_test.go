package fetch_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
)

// failing answers 503 for the paths holding part, the first times it is asked.
func failing(t *testing.T, target, part string, times int32) string {
	t.Helper()

	to, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}

	proxy := httputil.NewSingleHostReverseProxy(to)

	var seen atomic.Int32

	front := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if strings.Contains(req.URL.Path, part) && seen.Add(1) <= times {
			resp.WriteHeader(http.StatusServiceUnavailable)

			return
		}

		proxy.ServeHTTP(resp, req)
	}))
	t.Cleanup(front.Close)

	return front.URL
}

const always = 1 << 20

func TestADisputeIsAskedForAgainAndNeverReadAsNone(t *testing.T) {
	t.Parallel()

	site := recheckedSite(t)
	site.hub.Package = `{"versions":[{"version":"1.0.0","disputed":"wrong sums"}]}`

	client := site.hub.Client()
	client.HubURL = failing(t, site.hub.Server.URL, "/v0/packages/", 1)

	doubts, err := client.Doubts(context.Background(), acmeLib, v100)
	if err != nil || len(doubts) != 1 {
		t.Fatal(doubts, err)
	}

	client = site.hub.Client()
	client.HubURL = failing(t, site.hub.Server.URL, "/v0/packages/", always)

	_, err = client.Doubts(context.Background(), acmeLib, v100)
	if !errors.Is(err, fetch.ErrNetwork) {
		t.Fatal(err)
	}
}

func TestReCheckedIsNotJudgedUnlessLookedUp(t *testing.T) {
	t.Parallel()

	for _, down := range []struct {
		part  string
		times int32
		works bool
	}{
		{part: "/log/checkpoint", times: 1, works: true},
		{part: "/v0/packages/", times: always, works: false},
		{part: "/recheck/signed", times: always, works: false},
	} {
		site := recheckedSite(t)
		site.hub.Verdict = checkerSigned(
			t, site.checker, verdictLine(t, v100, site.hub.Sum, true),
		)

		client := site.client(t)
		client.HubURL = failing(t, site.hub.Server.URL, down.part, down.times)

		err := add(t, client, floorDir(t, "re-checked"))

		switch {
		case down.works && err != nil:
			t.Error(down.part, err)
		case !down.works && (!errors.Is(err, fetch.ErrNetwork) ||
			strings.Contains(err.Error(), "min_tier")):
			t.Error(down.part, err)
		default:
		}
	}
}

func TestAProofNobodyServesIsAnOutageNotTampering(t *testing.T) {
	t.Parallel()

	for _, status := range []int{http.StatusNotFound, http.StatusServiceUnavailable} {
		site := recheckedSite(t)

		to, err := url.Parse(site.hub.Server.URL)
		if err != nil {
			t.Fatal(err)
		}

		proxy := httputil.NewSingleHostReverseProxy(to)
		front := httptest.NewServer(http.HandlerFunc(
			func(resp http.ResponseWriter, req *http.Request) {
				if strings.Contains(req.URL.Path, "/log/proof/") {
					resp.WriteHeader(http.StatusServiceUnavailable)

					return
				}

				if strings.Contains(req.URL.Path, "/log/tile/") {
					resp.WriteHeader(status)

					return
				}

				proxy.ServeHTTP(resp, req)
			},
		))
		t.Cleanup(front.Close)

		client := site.hub.Client()
		client.HubURL, client.FilesURL = front.URL, front.URL

		_, err = client.Add(context.Background(), t.TempDir(), acmeLib)
		if fetch.ExitCode(err) != fetch.ExitNetwork {
			t.Error(status, err)
		}
	}
}
