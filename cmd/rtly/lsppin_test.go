package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

// The editor offers this command where an update would take an advised version.
//
//nolint:paralleltest // runHub sets the environment
func TestAddingAnExactVersionPassesByAnAdvisedNewerOne(t *testing.T) {
	release := func() fetchtest.Release {
		return fetchtest.Release{
			Time: time.Now().Add(-400 * time.Hour), Claims: provedClaims,
			Data: fetchtest.TarWith(t, "module a\n"),
		}
	}
	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: release(), "1.0.1": release(), ver102: release(),
	})
	runHub(t, hub)
	mustRun(t, "add", "github.com/acme/lib@1.0.0")

	hub.Advisories = `{"advisories":[{"id":"RTLY-9","name":"github.com/acme/lib",` +
		`"versions":["1.0.0","1.0.2"],"severity":"critical","summary":"backdoor","url":""}]}`

	mustRun(t, "add", "github.com/acme/lib@1.0.1")

	locked, err := os.ReadFile("rtly.lock")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(locked), `version = "1.0.1"`) {
		t.Errorf("locked: %s", locked)
	}
}
