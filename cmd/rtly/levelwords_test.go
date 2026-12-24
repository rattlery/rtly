package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestToolchainLevelIsTheOneInfoShows(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := oneHub(t)
	served.Package = `{"versions":[{"version":"1.0.0","tier":"partial","via":"ci",` +
		`"recheck":{"status":"rechecked"}}]}`
	served.Verdict = wordSigned

	got := shownLevel(served.Client())(t.Context(), "github.com/acme/lib", ver100, "ci-built")
	if got != fetch.TierRechecked {
		t.Errorf("level = %q", got)
	}

	info := mustRun(t, cmdInfo, libName)
	if !strings.Contains(info, "Trust: "+got+"\n") {
		t.Errorf("info = %q", info)
	}
}

func TestDiffOfAnImportSaysWhoReadTheClaims(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Time{}, Claims: "{}", Data: fetchtest.Tar(t)},
	})
	runHub(t, served)

	via := "ci"
	under := served.Server.Config.Handler
	served.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v0/packages/github.com/acme/lib" {
				under.ServeHTTP(resp, r)

				return
			}

			_, err := io.WriteString(resp, `{"versions":[{"version":"1.0.0","via":"`+via+`"}]}`)
			if err != nil {
				t.Error(err)
			}
		},
	)

	has(t, mustRun(t, cmdDiff, libName, ver100, ver100), "(claimed by the publisher)")

	via = "import"

	has(t, mustRun(t, cmdDiff, libName, ver100, ver100), "(read from source by Rattlery)")
}

func TestInfoSaysWhyMinTierRefusesIt(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := oneHub(t)
	served.Verdict = wordSigned

	put(t, "rtly.toml", "min_tier = \"re-checked\"\n")

	const line = "min_tier re-checked refuses it: some properties are not proved\n"

	for proved, refused := range map[string]bool{"1": true, "2": false} {
		served.Package = `{"versions":[{"version":"1.0.0","tier":"partial","via":"ci",` +
			`"recheck":{"status":"rechecked","total":2,"proved":` + proved + `}}]}`

		info := mustRun(t, cmdInfo, libName)
		if strings.Contains(info, line) != refused {
			t.Errorf("proved %s: %q", proved, info)
		}
	}
}
