package main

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
	"github.com/rattlery/rtly/internal/graph"
)

func TestOutdatedSaysAWithdrawnVersionIsNotFine(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, each := range []withdrawal{ //nolint:paralleltest // t.Chdir
		{
			name: "deprecated", page: `{"deprecated":{"message":"moved","successor":"acme/new"}}`,
			yankedAs: `"yanked":false`, want: "deprecated: moved. Use github.com/acme/new instead.",
		},
		{
			name: "yanked", page: `{}`, want: "yanked: broken build",
			yankedAs: `"yanked":true,"yank_reason":"broken build"`,
		},
	} {
		t.Run(each.name, func(t *testing.T) { checkWithdrawn(t, each) })
	}
}

type withdrawal struct{ name, page, yankedAs, want string }

func checkWithdrawn(t *testing.T, each withdrawal) {
	t.Helper()
	t.Chdir(t.TempDir())

	hub := fetchtest.New(t, "acme", "lib", map[string][]byte{
		ver100: fetchtest.Tar(t), ver110: fetchtest.TarWith(t, "module b\n"),
	})
	client := hub.Client()

	_, err := client.Add(context.Background(), ".", libName+"@"+ver110)
	if err != nil {
		t.Fatal(err)
	}

	var pages atomic.Int32

	hub.Package = each.page
	hub.Mutate = func(path string, body []byte) []byte {
		if strings.HasPrefix(path, "/v0/packages/") {
			pages.Add(1)
		}

		if strings.HasPrefix(path, "/index/") {
			return yankNewest(body, each.yankedAs)
		}

		return body
	}

	got, err := loadGraph()
	if err != nil {
		t.Fatal(err)
	}

	client.Reuse = true
	requirePagesAhead(t, client, &got, &pages)

	rows, unread, err := collectOutdated(context.Background(), client, &got, []string{libName})
	if err != nil || len(rows) != 1 || unread != 0 {
		t.Fatalf("%+v %d %v", rows, unread, err)
	}

	has(t, formatOutdated(rows), libName, each.want)

	var out bytes.Buffer

	err = printJSON(&out, outdatedAsJSON(rows))
	if err != nil || pages.Load() != 1 {
		t.Fatal(err, pages.Load())
	}

	has(t, out.String(), `"state": "`+each.want+`"`)
}

func requirePagesAhead(t *testing.T, client *fetch.Client, got *graph.Graph, pages *atomic.Int32) {
	t.Helper()
	warmGraph(context.Background(), client, got)

	if pages.Load() != 1 {
		t.Fatal("package pages not read ahead:", pages.Load())
	}
}

//nolint:paralleltest // t.Chdir
func TestOutdatedCountsAPackagePageItCannotRead(t *testing.T) {
	client, _, pkg := updateFixture(t, 200*time.Hour, assumedClaims)

	down := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.Header().Set("Content-Type", "text/html")
		resp.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(down.Close)

	client.FilesURL, client.HubURL = client.HubURL, down.URL

	got, err := loadGraph()
	if err != nil {
		t.Fatal(err)
	}

	_, unread, err := collectOutdated(context.Background(), client, &got, []string{pkg.Name})
	if err != nil || unread != 1 {
		t.Fatal(unread, err)
	}

	has(t, unreadState(unread), "whether 1 locked version is deprecated is unknown")
}

func yankNewest(body []byte, yankedAs string) []byte {
	lines := bytes.Split(body, []byte("\n"))
	for i := range lines {
		if bytes.Contains(lines[i], []byte(`"vers":"`+ver110+`"`)) {
			lines[i] = bytes.Replace(lines[i], []byte(`"yanked":false`), []byte(yankedAs), 1)
		}
	}

	return bytes.Join(lines, []byte("\n"))
}
