package fetch_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

// local is a server on this machine that answers every path with status.
func local(t *testing.T, status int) string {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.WriteHeader(status)
	}))
	t.Cleanup(server.Close)

	return server.URL
}

func TestALocalHubIsItsOwnFileHostOnlyWhenItServesTheFiles(t *testing.T) {
	t.Setenv("RTLY_FILES", "")

	serves := local(t, http.StatusOK)

	got := fetch.HostsFor(serves)
	if got.Files != serves || got.Mirror != "" {
		t.Error(got)
	}

	got = fetch.HostsFor(local(t, http.StatusNotFound))
	if got.Files != fetch.DefaultFilesURL || got.Mirror != fetch.DefaultMirrorURL {
		t.Error(got)
	}

	t.Setenv("RTLY_FILES", "https://own.example")

	client, err := fetch.New(serves)
	if err != nil || client.FilesURL != "https://own.example" {
		t.Fatal(err)
	}
}

//nolint:paralleltest // reads the shared fake clock
func TestAHubThatServesItsFilesIsWaitedForAndAskedOnce(t *testing.T) {
	files := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: fetchtest.Tar(t)})

	for _, status := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		client := files.Client()
		client.HubURL = busyFirst(t, files.Server.Config.Handler, status, 40*time.Second)
		client.FilesURL = client.HubURL
		fetch.OneHost(client)

		_, _, err := client.Notices(t.Context(), acmeLib, v100)
		if err != nil {
			t.Errorf("%d: %v", status, err)
		}
	}

	client := files.Client()
	address, asked := refusing(t, files.Server.Config.Handler, http.StatusServiceUnavailable,
		"/", "/index/")
	client.HubURL, client.FilesURL = address, address
	fetch.OneHost(client)

	spec := fetch.Spec{Owner: "acme", Name: "lib", Version: ""}

	_, err := client.Resolve(t.Context(), spec)
	first := asked.Load()
	_, again := client.Resolve(t.Context(), spec)

	if err == nil || again == nil || asked.Load() != first {
		t.Fatal(err, first, asked.Load())
	}
}

func TestASlowOrDeadLocalHubSaysWhereTheFilesComeFrom(t *testing.T) {
	t.Setenv("RTLY_FILES", "")

	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()

	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		<-req.Context().Done()
	}))
	t.Cleanup(slow.Close)

	for _, address := range []string{gone.URL, slow.URL} {
		client, err := fetch.New(address)
		if err != nil {
			t.Fatal(err)
		}

		var said strings.Builder

		client.Warnings = &said
		client.NameFilesHost(client.FilesURL + "/root.json")
		client.NameFilesHost(client.FilesURL + "/root.json")

		if strings.Count(said.String(), "\n") != 1 ||
			!strings.Contains(said.String(), address+" did not serve the files") {
			t.Error(address, said.String())
		}
	}
}
