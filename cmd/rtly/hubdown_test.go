package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/graph"
)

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
