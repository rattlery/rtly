package fetch_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

// The hub answers a path it lacks with a page of the site.
func TestNeverPublishedIsA404OfTheHub(t *testing.T) {
	t.Parallel()

	for status, kind := range map[int]string{
		http.StatusNotFound:  "text/html; charset=utf-8",
		http.StatusForbidden: "text/html",
		http.StatusOK:        "text/html; charset=utf-8",
	} {
		page := func(resp http.ResponseWriter, _ *http.Request) {
			resp.Header().Set("Content-Type", kind)
			resp.WriteHeader(status)
		}
		server := httptest.NewServer(http.HandlerFunc(page))
		t.Cleanup(server.Close)

		client := fetchtest.New(t, "acme", "other", nil).Client()
		client.HubURL, client.FilesURL = server.URL, server.URL
		spec := fetch.Spec{Owner: "github.com/nobody", Name: libName, Version: v100}

		_, err := client.Released(context.Background(), spec)
		if err == nil || fetch.NeverPublished(err) != (status == http.StatusNotFound) {
			t.Error(status, err)
		}
	}
}

func TestAFailingHubAndAFilesHost404AreNotNeverPublished(t *testing.T) {
	t.Parallel()

	down := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(down.Close)

	files := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(files.Close)

	client := fetchtest.New(t, "acme", "other", nil).Client()
	client.HubURL, client.FilesURL = down.URL, files.URL
	spec := fetch.Spec{Owner: "github.com/nobody", Name: libName, Version: v100}

	_, err := client.Released(context.Background(), spec)
	if err == nil || fetch.NeverPublished(err) {
		t.Fatal(err)
	}
}
