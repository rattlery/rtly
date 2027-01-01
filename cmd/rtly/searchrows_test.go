package main

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
)

const signedRead = "/v0/packages/github.com/acme/lib/1.0.0/recheck/signed"

func rowsHub(t *testing.T, signed string) func() []string {
	t.Helper()

	var (
		lock  sync.Mutex
		asked []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Path != searchPath {
			lock.Lock()
			defer lock.Unlock()

			asked = append(asked, req.URL.Path)

			resp.WriteHeader(http.StatusNotFound)

			return
		}

		reply(t, resp, `{"packages":[{"owner":"github.com/acme","name":"lib","latest":"1.0.0",`+
			`"tier":"proved","via":"ci","latest_recheck":{"status":"rechecked"`+signed+`}}],"total":1}`)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("RTLY_HUB", srv.URL)
	t.Chdir(t.TempDir())

	return func() []string {
		lock.Lock()
		defer lock.Unlock()

		return slices.Clone(asked)
	}
}

func TestSearchJudgesARowWithoutReadingThePackage(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, each := range []struct { //nolint:paralleltest // t.Chdir
		name, signed, trust string
		reads               []string
		note                bool
	}{
		{name: "signed", signed: `,"signed":true`, trust: "re-checked", note: false, reads: nil},
		{name: "unsigned", signed: `,"signed":false`, trust: fetch.TierCIBuilt, note: true, reads: nil},
		{name: "not said", signed: "", trust: fetch.TierCIBuilt, note: true, reads: []string{signedRead}},
	} {
		t.Run(each.name, func(t *testing.T) {
			asked := rowsHub(t, each.signed)

			out := mustRun(t, cmdSearch, "lib", "--json")
			if !strings.Contains(out, `"trust": "`+each.trust+`"`) ||
				strings.Contains(out, `"recheck_note"`) != each.note {
				t.Error(out)
			}

			if got := asked(); !slices.Equal(got, each.reads) {
				t.Error(got)
			}
		})
	}
}
