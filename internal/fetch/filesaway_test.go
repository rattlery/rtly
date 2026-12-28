package fetch_test

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

// redirectingHub redirects archives to files, as the hub does.
func redirectingHub(
	t *testing.T, served *fetchtest.Hub, files string, redirects *atomic.Int64,
) string {
	t.Helper()

	inner := served.Server.Config.Handler
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		sum, archive := strings.CutPrefix(req.URL.Path, "/v0/archive/")
		if !archive {
			inner.ServeHTTP(resp, req)

			return
		}

		redirects.Add(1)
		//nolint:gosec // a test server redirecting to a test server
		http.Redirect(resp, req, files+"/a/"+sum, http.StatusFound)
	}))
	t.Cleanup(srv.Close)

	return srv.URL
}

func deadFiles(t *testing.T) map[string]string {
	t.Helper()

	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()

	answering := func(status int) string {
		srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
			resp.WriteHeader(status)
		}))
		t.Cleanup(srv.Close)

		return srv.URL
	}

	var config net.ListenConfig

	silent, err := config.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = silent.Close() }) //nolint:errcheck // a test listener

	return map[string]string{
		"refused": gone.URL,
		"down":    answering(521),
		"blocked": answering(http.StatusForbidden),
		"busy":    answering(http.StatusTooManyRequests),
		"silent":  "http://" + silent.Addr().String(),
	}
}

//nolint:paralleltest // SetHubWait and SetFilesWait change package variables
func TestArchivesComeFromTheMirrorWhenTheFilesHostFails(t *testing.T) {
	t.Cleanup(fetch.SetFilesWait(100*time.Millisecond, time.Second))

	first, second := fetchtest.Tar(t), fetchtest.TarWith(t, "module other\n")
	served := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: first, v110: second})

	for name, files := range deadFiles(t) {
		var redirects atomic.Int64

		wait := 10 * time.Second
		if name == "silent" {
			wait = 500 * time.Millisecond
		}

		t.Cleanup(fetch.SetHubWait(wait))

		client := served.Client()
		client.CacheDir = t.TempDir()
		client.HubURL, client.FilesURL = redirectingHub(t, served, files, &redirects), files
		client.MirrorURL = served.Server.URL

		for _, data := range [][]byte{first, second} {
			got, err := fetch.Download(context.Background(), client, sumOf(data))
			if err != nil || sumOf(got) != sumOf(data) {
				t.Fatal(name, err)
			}
		}

		if redirects.Load() != 2 {
			t.Errorf("%s: %d redirects, want one for each archive", name, redirects.Load())
		}
	}
}

//nolint:paralleltest // SetHubWait and SetFilesWait change package variables
func TestAddWorksFromTheMirrorAlone(t *testing.T) {
	t.Cleanup(fetch.SetHubWait(200 * time.Millisecond))
	t.Cleanup(fetch.SetFilesWait(100*time.Millisecond, time.Second))

	served := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: fetchtest.Tar(t)})
	mirror := httptest.NewServer(
		http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
			if strings.HasPrefix(req.URL.Path, "/v0/packages/") {
				_, _ = resp.Write([]byte("{}")) //nolint:errcheck // a test server

				return
			}

			served.Server.Config.Handler.ServeHTTP(resp, req)
		}),
	)
	t.Cleanup(mirror.Close)

	for name, dead := range deadFiles(t) {
		if name == "busy" || name == "blocked" {
			continue
		}

		var warned bytes.Buffer

		client := served.Client()
		client.CacheDir = t.TempDir()
		client.HubURL, client.FilesURL = dead, strings.Replace(dead, "127.0.0.1", "localhost", 1)
		client.MirrorURL = mirror.URL
		client.Warnings = &warned

		_, err := client.Add(context.Background(), t.TempDir(), acmeLib)
		if err != nil {
			t.Fatal(name, err)
		}

		if strings.Count(warned.String(), "reading from its mirror") != 1 {
			t.Errorf("%s: %q", name, warned.String())
		}
	}
}

func TestAHubThatOnlyRedirectsIsNotBlamedForTheFilesHost(t *testing.T) {
	t.Parallel()

	data := fetchtest.Tar(t)
	served := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: data})

	for name, files := range deadFiles(t) {
		if name != "refused" && name != "down" {
			continue
		}

		var redirects atomic.Int64

		client := served.Client()
		client.CacheDir = t.TempDir()
		client.HubURL, client.FilesURL = redirectingHub(t, served, files, &redirects), files

		for range 2 {
			_, err := fetch.Download(context.Background(), client, sumOf(data))
			if !errors.Is(err, fetch.ErrNetwork) ||
				!strings.Contains(err.Error(), fetchHost(files)) ||
				strings.Contains(err.Error(), "the hub") {
				t.Fatal(name, err)
			}
		}
	}
}

// filesBehind redirects archives to a files host whose mirror is the test hub.
func filesBehind(
	t *testing.T, served *fetchtest.Hub, files http.HandlerFunc,
) *fetch.Client {
	t.Helper()

	host := httptest.NewServer(files)
	t.Cleanup(host.Close)

	client := served.Client()
	client.CacheDir = t.TempDir()
	client.HubURL = redirectingHub(t, served, host.URL, new(atomic.Int64))
	client.FilesURL = host.URL
	client.MirrorURL = served.Server.URL

	return client
}

//nolint:paralleltest // SetFilesWait changes package variables
func TestABodyTheFilesHostDoesNotFinishComesFromTheMirror(t *testing.T) {
	t.Cleanup(fetch.SetFilesWait(time.Second, 200*time.Millisecond))

	data := fetchtest.Tar(t)
	served := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: data})

	cutShort := func(resp http.ResponseWriter, _ *http.Request) {
		resp.Header().Set("Content-Length", "1000000")
		_, _ = resp.Write([]byte("half")) //nolint:errcheck // a test server
	}
	quiet := func(resp http.ResponseWriter, req *http.Request) {
		cutShort(resp, req)
		_ = http.NewResponseController(resp).Flush() //nolint:errcheck // a test server

		<-req.Context().Done()
	}

	for _, files := range []http.HandlerFunc{cutShort, quiet} {
		client := filesBehind(t, served, files)

		got, err := fetch.Download(context.Background(), client, sumOf(data))
		if err != nil || sumOf(got) != sumOf(data) {
			t.Fatal(err)
		}
	}
}

func TestAFileMissingOnTheFilesHostIsNotABadLockRow(t *testing.T) {
	t.Parallel()

	data := fetchtest.Tar(t)
	served := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: data})

	client := filesBehind(t, served, http.NotFound)
	client.MirrorURL = ""

	_, err := fetch.Download(context.Background(), client, sumOf(data))
	if !errors.Is(err, fetch.ErrNetwork) || strings.Contains(err.Error(), "lock row") {
		t.Fatal(err)
	}

	client = filesBehind(t, served, http.NotFound)

	got, err := fetch.Download(context.Background(), client, sumOf(data))
	if err != nil || sumOf(got) != sumOf(data) {
		t.Fatal(err)
	}
}

func TestAMirrorWithoutTheFileIsNotABadLockRow(t *testing.T) {
	t.Parallel()

	served := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: fetchtest.Tar(t)})
	mirror := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(mirror.Close)

	client := filesBehind(t, served, func(resp http.ResponseWriter, _ *http.Request) {
		resp.WriteHeader(http.StatusBadGateway)
	})
	client.MirrorURL = mirror.URL

	for range 2 {
		_, err := fetch.Download(context.Background(), client, strings.Repeat("0", 64))
		if !errors.Is(err, fetch.ErrNetwork) ||
			!strings.Contains(err.Error(), fetchHost(client.FilesURL)+" had a problem (502)") ||
			!strings.Contains(err.Error(), fetchHost(mirror.URL)+" has no copy of this file") {
			t.Fatal(err)
		}
	}
}

func TestAMirrorThatFailsTooLeavesTheFilesHost(t *testing.T) {
	t.Parallel()

	data := fetchtest.Tar(t)
	served := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: data})

	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()

	var asked atomic.Int64

	client := filesBehind(t, served, func(resp http.ResponseWriter, _ *http.Request) {
		if asked.Add(1) == 1 {
			resp.WriteHeader(http.StatusBadGateway)

			return
		}

		_, _ = resp.Write(data) //nolint:errcheck // a test server
	})
	client.MirrorURL = gone.URL

	got, err := fetch.Download(context.Background(), client, sumOf(data))
	if err != nil || sumOf(got) != sumOf(data) {
		t.Fatal(err)
	}
}

func TestTheMirrorDoesNotGoRoundALegalBlockOrTheHash(t *testing.T) {
	t.Parallel()

	data := fetchtest.Tar(t)
	served := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: data})

	client := filesBehind(t, served, func(resp http.ResponseWriter, _ *http.Request) {
		resp.WriteHeader(http.StatusUnavailableForLegalReasons)
	})

	_, err := fetch.Download(context.Background(), client, sumOf(data))
	if err == nil || !strings.Contains(err.Error(), "451") {
		t.Fatal(err)
	}

	wrong := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		_, _ = resp.Write([]byte("other bytes")) //nolint:errcheck // a test server
	}))
	t.Cleanup(wrong.Close)

	client = filesBehind(t, served, func(resp http.ResponseWriter, _ *http.Request) {
		resp.WriteHeader(http.StatusBadGateway)
	})
	client.MirrorURL = wrong.URL

	_, err = fetch.Download(context.Background(), client, sumOf(data))
	if !errors.Is(err, fetch.ErrVerify) {
		t.Fatal(err)
	}
}

func TestTheMirrorComesFromTheEnvironmentOrTheProject(t *testing.T) {
	dir := t.TempDir()

	t.Setenv("RTLY_FILES", "")

	if got := fetch.MirrorURL(dir); got != fetch.DefaultMirrorURL {
		t.Error(got)
	}

	t.Setenv("RTLY_FILES", "https://files.example")

	if got := fetch.MirrorURL(dir); got != "" {
		t.Error(got)
	}

	err := os.WriteFile(filepath.Join(dir, "rtly.toml"),
		[]byte("files_mirror = \"https://mirror.example\"\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	if got := fetch.MirrorURL(dir); got != "https://mirror.example" {
		t.Error(got)
	}

	t.Setenv("RTLY_MIRROR", "")

	if got := fetch.MirrorURL(dir); got != "" {
		t.Error(got)
	}
}

func TestADamagedCacheFileIsFetchedAgainFromTheMirror(t *testing.T) {
	t.Parallel()

	data := fetchtest.Tar(t)
	served := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: data})
	client := filesBehind(t, served, func(resp http.ResponseWriter, _ *http.Request) {
		resp.WriteHeader(http.StatusBadGateway)
	})
	saved := filepath.Join(client.CacheDir, sumOf(data))

	err := os.WriteFile(saved, []byte("damaged"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	_, err = fetch.Download(context.Background(), client, sumOf(data))
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(saved) //nolint:gosec // a test file
	if err != nil || sumOf(got) != sumOf(data) {
		t.Fatal(err)
	}
}

func serve(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	return srv.URL
}

func status(code int) http.HandlerFunc {
	return func(resp http.ResponseWriter, _ *http.Request) { resp.WriteHeader(code) }
}

func junk(resp http.ResponseWriter, _ *http.Request) {
	_, _ = resp.Write([]byte("junk")) //nolint:errcheck // a test server
}

func hang(_ http.ResponseWriter, req *http.Request) { <-req.Context().Done() }

// downloads fetches each archive in one run, and fails well before the archive deadline.
func downloads(t *testing.T, client *fetch.Client, archives ...[]byte) []error {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	client.CacheDir = t.TempDir()
	out := make([]error, 0, len(archives))

	for _, data := range archives {
		got, err := fetch.Download(ctx, client, sumOf(data))
		if err == nil && sumOf(got) != sumOf(data) {
			t.Fatal("other bytes")
		}

		out = append(out, err)
	}

	return out
}

//nolint:paralleltest // SetHubWait and SetFilesWait change package variables
func TestASlowFilesHostStillWinsWhenTheMirrorCannotHelp(t *testing.T) {
	t.Cleanup(fetch.SetHubWait(2 * time.Second))
	t.Cleanup(fetch.SetFilesWait(100*time.Millisecond, 500*time.Millisecond))

	first, second := fetchtest.Tar(t), fetchtest.TarWith(t, "module other\n")
	served := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: first, v110: second})
	slow := func(resp http.ResponseWriter, req *http.Request) {
		select {
		case <-time.After(300 * time.Millisecond):
			served.Server.Config.Handler.ServeHTTP(resp, req)
		case <-req.Context().Done():
		}
	}

	mirrors := map[string]http.HandlerFunc{
		"forbidden": status(http.StatusForbidden),
		"not found": http.NotFound,
		"bad bytes": junk,
		"hanging":   hang,
	}

	for name, mirror := range mirrors {
		for _, hubAway := range []bool{false, true} {
			client := served.Client()
			client.FilesURL = serve(t, slow)
			client.MirrorURL = serve(t, mirror)
			client.HubURL = serve(t, status(521))

			if !hubAway {
				client.HubURL = redirectingHub(t, served, client.FilesURL, new(atomic.Int64))
			}

			for _, err := range downloads(t, client, first, second) {
				if err != nil {
					t.Error(name, hubAway, err)
				}
			}
		}
	}
}

func TestBadBytesOnTheMirrorAreTakenFromTheFilesHost(t *testing.T) {
	t.Parallel()

	first, second := fetchtest.Tar(t), fetchtest.TarWith(t, "module other\n")
	served := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: first, v110: second})

	var failed atomic.Bool

	client := served.Client()
	client.HubURL = serve(t, status(521))
	client.FilesURL = serve(t, func(resp http.ResponseWriter, req *http.Request) {
		if !failed.Swap(true) {
			resp.WriteHeader(http.StatusInternalServerError)

			return
		}

		served.Server.Config.Handler.ServeHTTP(resp, req)
	})
	client.MirrorURL = serve(t, func(resp http.ResponseWriter, req *http.Request) {
		if strings.HasPrefix(req.URL.Path, "/a/") {
			junk(resp, req)

			return
		}

		served.Server.Config.Handler.ServeHTTP(resp, req)
	})

	for _, err := range downloads(t, client, first, second) {
		if err != nil {
			t.Error(err)
		}
	}
}

func TestABlockedArchiveIsNotTakenFromTheMirror(t *testing.T) {
	t.Parallel()

	first, second := fetchtest.Tar(t), fetchtest.TarWith(t, "module other\n")
	served := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: first, v110: second})

	for _, code := range []int{
		http.StatusTooManyRequests, http.StatusInternalServerError, 521,
	} {
		var failed atomic.Bool

		client := served.Client()
		client.FilesURL = serve(t, func(resp http.ResponseWriter, req *http.Request) {
			if !failed.Swap(true) {
				resp.WriteHeader(code)

				return
			}

			served.Server.Config.Handler.ServeHTTP(resp, req)
		})
		client.MirrorURL = served.Server.URL
		client.HubURL = serve(t, func(resp http.ResponseWriter, req *http.Request) {
			sum, archive := strings.CutPrefix(req.URL.Path, "/v0/archive/")

			switch {
			case archive && sum == sumOf(second):
				resp.WriteHeader(http.StatusUnavailableForLegalReasons)
			case archive:
				//nolint:gosec // a test server redirecting to a test server
				http.Redirect(resp, req, client.FilesURL+"/a/"+sum, http.StatusFound)
			default:
				served.Server.Config.Handler.ServeHTTP(resp, req)
			}
		})

		got := downloads(t, client, first, second)
		if got[0] != nil || got[1] == nil || !strings.Contains(got[1].Error(), "451") {
			t.Error(code, got)
		}
	}
}

func fetchHost(address string) string { return strings.TrimPrefix(address, "http://") }
