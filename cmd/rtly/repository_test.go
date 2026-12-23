package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestARepositoryNameGetsItsPackages(t *testing.T) {
	const rows = `{"total":3,"packages":[` +
		`{"owner":"github.com/acme","name":"glob","repository":"https://github.com/acme/seeds"},` +
		`{"owner":"github.com/acme","name":"csv","repository":"https://github.com/acme/seeds.git"},` +
		`{"owner":"github.com/acme","name":"else","repository":"https://github.com/acme/seeds-fork"}]}`

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Path != searchPath {
			http.NotFound(resp, req)

			return
		}

		_, err := io.WriteString(resp, rows)
		if err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("RTLY_HUB", srv.URL)
	t.Chdir(t.TempDir())

	code, _, errText := runCLI(t, cmdInfo, "github.com/acme/seeds")
	if code != exitRefused || !strings.Contains(errText, "is a repository, not a package. "+
		"These packages come from it (2): github.com/acme/csv, github.com/acme/glob. "+
		"Run: rtly info github.com/acme/csv") {
		t.Errorf("code %d, err %q", code, errText)
	}
}
