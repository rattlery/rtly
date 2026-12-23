package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
)

// Claims come only from the hub, so no version is taken without them.
//
//nolint:paralleltest // t.Chdir
func TestUpdateStopsWhenTheOldClaimsCannotBeRead(t *testing.T) {
	for _, mode := range []updateMode{applyUpdate, previewUpdate} {
		client, out, pkg := updateFixture(t, 200*time.Hour, assumedClaims)

		down := httptest.NewServer(http.NotFoundHandler())
		down.Close()

		client.FilesURL, client.HubURL = client.HubURL, down.URL

		deps := env{
			stdin: nil, stdout: out, errlog: nil, client: nil, canPublish: false, progress: nil,
		}

		changed, err := updateOne(context.Background(), deps, client, &pkg, mode)
		if !errors.Is(err, fetch.ErrNetwork) || changed || pkg.Version != ver100 {
			t.Fatalf("%v %v %q", changed, err, out)
		}
	}
}

func TestUpdateSaysNothingChangedWhenNothingAnswers(t *testing.T) {
	updateFixture(t, 200*time.Hour, assumedClaims)

	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()

	t.Setenv("RTLY_HUB", down.URL)
	t.Setenv("RTLY_FILES", down.URL)

	code, _, errText := runCLI(t, cmdUpdate)
	if code == exitOK || !strings.Contains(errText, "could not ask the hub, nothing changed") {
		t.Fatalf("%d %q", code, errText)
	}
}

//nolint:paralleltest // t.Chdir
func TestOutdatedListsFromTheStaticCopyWhenTheHubIsDown(t *testing.T) {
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

	row, found, err := outdatedRowFor(context.Background(), client, &got, graph.Node{
		Name: pkg.Name, Version: pkg.Version, Deps: nil, Installed: true,
	})
	if err != nil || !found || row.latest != ver110 || row.note != "contracts not checked" {
		t.Fatalf("%+v %v %v", row, found, err)
	}
}

//nolint:paralleltest // t.Chdir
func TestAddWithAHungHubEndsAfterOneShortWait(t *testing.T) {
	client, out, _ := updateFixture(t, 200*time.Hour, assumedClaims)
	hung := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		<-req.Context().Done()
	}))
	t.Cleanup(hung.Close)

	client.FilesURL, client.HubURL = client.HubURL, hung.URL
	deps := env{
		stdin: nil, stdout: out, errlog: nil, client: nil, canPublish: false, progress: nil,
	}
	start := time.Now()

	all, err := addTree(context.Background(), client, "github.com/acme/lib@1.1.0", true)
	if err != nil {
		t.Fatal(err)
	}

	reportAdded(context.Background(), deps, client, all, lock.File{Packages: nil})

	if took := time.Since(start); took > 15*time.Second {
		t.Errorf("add took %v: %q", took, out)
	}
}
