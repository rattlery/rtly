package main

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestAddNotesALicenceNeitherOSINorFSFApproves(t *testing.T) { //nolint:paralleltest // t.Chdir
	const (
		open   = "github.com/acme/open"
		closed = "github.com/acme/closed"
		note   = closed + "@1.0.0 has licence PolyForm-Small-Business-1.0.0, " +
			"which is not OSI or FSF approved: read its terms."
	)

	served := settleHub(t)
	served.AddReleases(t, closed, releasesOf(map[string][]byte{
		ver100: fetchtest.TarManifest(
			t, "module closed\n", `{"license":"PolyForm-Small-Business-1.0.0"}`,
		),
	}))
	served.AddReleases(t, open, releasesOf(map[string][]byte{
		ver100: fetchtest.TarManifest(t, "module open\n",
			`{"license":"MIT","deps":[{"name":"github.com/acme/closed","version":"1.0.0"}]}`),
	}))

	for _, args := range [][]string{
		{cmdAdd, flagDryRun, open},
		{cmdAdd, flagDryRun, flagJSON, open},
		{cmdAdd, open},
	} {
		out := mustRun(t, args...)
		has(t, out, note)

		if got := strings.Count(out, "OSI or FSF"); got != 1 {
			t.Errorf("%v: %d licence notes in %s", args, got, out)
		}
	}
}
