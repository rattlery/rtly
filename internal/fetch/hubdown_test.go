package fetch_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

type downHubCase struct {
	name, url, says string
	asked           int32
}

func downHubs(t *testing.T, asked *atomic.Int32) []downHubCase {
	t.Helper()

	serve := func(handle http.HandlerFunc) string {
		counted := func(resp http.ResponseWriter, req *http.Request) {
			asked.Add(1)
			handle(resp, req)
		}
		srv := httptest.NewServer(http.HandlerFunc(counted))
		t.Cleanup(srv.Close)

		return srv.URL
	}
	refusing := httptest.NewServer(http.NotFoundHandler())
	refusing.Close()

	hangs := func(_ http.ResponseWriter, req *http.Request) { <-req.Context().Done() }
	page := func(resp http.ResponseWriter, _ *http.Request) {
		resp.Header().Set("Content-Type", "text/html")
		resp.WriteHeader(521)
	}

	return []downHubCase{
		{name: "hangs", url: serve(hangs), says: "cannot reach the hub", asked: 2},
		{name: "refuses", url: refusing.URL, says: "cannot reach the hub", asked: 0},
		{
			name: "cloudflare page", url: serve(page),
			says: "the hub had a problem (521): try again later", asked: 1,
		},
	}
}

//nolint:paralleltest // SetSmallWait changes a package variable
func TestADownHubIsAskedOnceAndNamedRight(t *testing.T) {
	restore := fetch.SetSmallWait(2 * time.Second)
	defer restore()

	restoreHub := fetch.SetHubWait(time.Second)
	defer restoreHub()

	var asked atomic.Int32

	for _, down := range downHubs(t, &asked) {
		asked.Store(0)

		files := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
			v100: {Time: time.Time{}, Claims: "", Data: fetchtest.Tar(t)},
		})

		var warned bytes.Buffer

		client := files.Client()
		client.HubURL = down.url
		client.Warnings = &warned

		_, err := client.Add(context.Background(), t.TempDir(), acmeLib)
		if err != nil {
			t.Fatalf("%s: add: %v", down.name, err)
		}

		for range 2 {
			_, err = client.Package(context.Background(), acmeLib)
			if err == nil || !strings.Contains(err.Error(), down.says) {
				t.Fatalf("%s: package page: %v", down.name, err)
			}
		}

		if got := asked.Load(); got != down.asked {
			t.Errorf("%s: the hub was asked %d times", down.name, got)
		}

		if got := strings.Count(warned.String(), "could not be looked up"); got != 1 {
			t.Errorf("%s: %d warnings in %q", down.name, got, warned.String())
		}
	}
}

func TestABrokenFileHostIsNamed(t *testing.T) {
	t.Parallel()

	served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		v100: {Time: time.Time{}, Claims: "", Data: fetchtest.Tar(t)},
	})
	broken := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(broken.Close)

	noArchives := httptest.NewServer(
		http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
			if strings.HasPrefix(req.URL.Path, "/a/") {
				resp.WriteHeader(http.StatusInternalServerError)

				return
			}

			served.Server.Config.Handler.ServeHTTP(resp, req)
		}),
	)
	t.Cleanup(noArchives.Close)

	client := served.Client()
	client.HubURL = noArchives.URL
	client.FilesURL = broken.URL
	client.CacheDir = t.TempDir()

	_, err := client.Add(context.Background(), t.TempDir(), acmeLib)

	want := strings.TrimPrefix(broken.URL, "http://") + " had a problem (502): try again later"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatal(err)
	}
}

//nolint:paralleltest // SetHubWait changes a package variable
func TestAHungHubCostsOnlyTheShortWait(t *testing.T) {
	restore := fetch.SetHubWait(100 * time.Millisecond)
	defer restore()

	files := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		v100: {Time: time.Time{}, Claims: "", Data: fetchtest.Tar(t)},
	})
	hung := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		<-req.Context().Done()
	}))
	t.Cleanup(hung.Close)

	client := files.Client()
	client.HubURL = hung.URL

	start := time.Now()

	_, err := client.Add(context.Background(), t.TempDir(), acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("add took %v", took)
	}
}

func TestAPlain500SendsCopiedReadsToTheStaticHost(t *testing.T) {
	t.Parallel()

	var asked atomic.Int32

	broken := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		resp.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(broken.Close)

	files := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		v100: {Time: time.Time{}, Claims: "", Data: fetchtest.Tar(t)},
	})
	client := files.Client()
	client.HubURL = broken.URL

	for range 2 {
		_, err := client.Resolve(
			context.Background(),
			fetch.Spec{Owner: "github.com/acme", Name: libName, Version: ""},
		)
		if err != nil {
			t.Fatal(err)
		}
	}

	if got := asked.Load(); got != 1 {
		t.Errorf("the hub was asked %d times", got)
	}
}

//nolint:paralleltest // SetHubWait changes a package variable
func TestAReadWithNoCopyWaitsForASlowHub(t *testing.T) {
	restore := fetch.SetHubWait(50 * time.Millisecond)
	defer restore()

	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		time.Sleep(300 * time.Millisecond)
	}))
	t.Cleanup(slow.Close)

	client := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{}).Client()
	client.HubURL = slow.URL

	_, err := client.Search(context.Background(), "lib", 1)
	if err != nil {
		t.Fatal(err)
	}
}

func TestABusyHubSendsCopiedReadsToTheStaticHostAtOnce(t *testing.T) {
	t.Parallel()

	var asked atomic.Int32

	busy := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		resp.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(busy.Close)

	files := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		v100: {Time: time.Time{}, Claims: "", Data: fetchtest.Tar(t)},
	})
	client := files.Client()
	client.HubURL = busy.URL

	_, err := client.Add(context.Background(), t.TempDir(), acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	if got := asked.Load(); got != 1 {
		t.Errorf("the hub was asked %d times", got)
	}
}
