package main

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
)

func TestReCheckedMeansEveryClaimWasProved(t *testing.T) {
	t.Parallel()

	done := &hubRecheck{Status: recheckDone} //nolint:exhaustruct_v5 // status only

	for name, row := range map[string]struct {
		check                   *hubRecheck
		tier, via               string
		recheck, proof, shownAs string
	}{
		"every claim": {
			done, tierProved, viaCI, wordRechecked, wordPublisher, fetch.TierRechecked,
		},
		"partly proved": {done, tierPartial, viaCI, wordNotAll, "Partial", fetch.TierCIBuilt},
		"failed claim":  {done, "failed", viaCI, wordNotAll, wordFailed, fetch.TierCIBuilt},
		"at import": {
			nil, tierUnchecked, viaImport, wordUnchecked, wordNotSeen, fetch.TierImported,
		},
		"partly proved import": {
			done, tierPartial, viaImport, wordNotAll, "Partial", fetch.TierImported,
		},
		"import, every claim": {
			done, tierProved, viaImport, wordRechecked, wordImported, fetch.TierRechecked,
		},
	} {
		got := standingOf(row.tier, row.via, row.check)
		if got.Recheck != row.recheck || got.Proof != row.proof ||
			shownTrust(trustWord(row.via), got) != row.shownAs {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

const partlyPage = `{"versions":[{"version":"1.0.0","tier":"partial","via":"ci",` +
	`"recheck":{"status":"rechecked","total":3,"proved":2}}]}`

func TestPartlyProvedIsNotCalledReChecked(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := oneHub(t)
	served.Package = partlyPage
	served.Verdict = wordSigned

	const words = "Not all claims proved (2 of 3 properties)"

	info := mustRun(t, cmdInfo, libName)
	has(t, info, "Trust: ci-built\n", "Re-check: "+words)
	lacks(t, info, "e-checked")

	js := mustRun(t, cmdInfo, libName, flagJSON)
	has(t, js, `"recheck": "Not all claims proved"`, `"trust": "ci-built"`)
	lacks(t, js, `e-checked"`)

	added := mustRun(t, cmdAdd, libName)
	has(t, added, ": partial, 2 of 3 properties proved (ci-built)\n")
	lacks(t, added, "e-checked")
}

func TestInfoOfAPartialVersionWhoseClaimsAllPassed(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := oneHub(t)
	served.Verdict = wordSigned
	served.Package = strings.Replace(partlyPage, `"proved":2`, `"proved":3`, 1)

	put(t, "rtly.toml", "min_tier = \"re-checked\"\n")

	info := mustRun(t, cmdInfo, libName)
	has(t, info, "Re-check: Claims passed, package Partial",
		"min_tier re-checked takes it with a warning")
	lacks(t, info, wordNotAll)
	lacks(t, info, "refuses it")
}

//nolint:paralleltest // t.Chdir
func TestSearchCountsTheClaimsOfAPartlyProvedVersion(t *testing.T) {
	served := oneHub(t)
	under := served.Server.Config.Handler
	served.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			body := partlyPage

			switch req.URL.Path {
			case searchPath:
				body = `{"packages":[{"owner":"acme","name":"lib","latest":"1.0.0","tier":"partial"}],"total":1}`
			case "/v0/packages/" + libName:
			default:
				under.ServeHTTP(resp, req)

				return
			}

			_, err := io.WriteString(resp, body)
			if err != nil {
				t.Error(err)
			}
		},
	)

	has(t, mustRun(t, cmdSearch, "lib"), "  partial, 2 of 3 properties proved (ci-built)")

	js := mustRun(t, cmdSearch, "lib", flagJSON)
	has(t, js, `"recheck": "Not all claims proved"`, `"trust": "ci-built"`)
}
