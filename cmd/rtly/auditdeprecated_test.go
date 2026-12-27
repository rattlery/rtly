package main

import (
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

//nolint:paralleltest // t.Chdir
func TestAuditCallsNoVersionFreeOfADeprecation(t *testing.T) {
	for pin, advice := range map[string]string{
		"github.com/acme/lib": "github.com/acme/lib: rtly audit --fix takes 1.1.0. " +
			"The deprecation covers that version too.\n",
		"github.com/acme/lib@=1.0.0": "github.com/acme/lib: rtly.toml asks for =1.0.0. " +
			"rtly update --latest github.com/acme/lib takes 1.1.0. The deprecation covers that version too.\n",
	} {
		t.Run(pin, func(t *testing.T) {
			served := fetchtest.NewWith(t, "acme", "lib", releasesOf(map[string][]byte{
				ver100: fetchtest.TarWith(t, "a\n"),
			}))
			served.Advisories = noAdvisories
			runHub(t, served)
			mustRun(t, cmdAdd, pin)
			served.AddPackage(
				t,
				"acme",
				"lib",
				map[string][]byte{ver110: fetchtest.TarWith(t, "b\n")},
			)

			served.Advisories = `{"advisories":[{"id":"RTLY-1","name":"github.com/acme/lib",` +
				`"severity":"high","versions":["1.0.0"]}]}`
			served.Package = `{"deprecated":{"message":"unmaintained"},"versions":[]}`

			code, out, errText := runCLI(t, cmdAudit)
			if code != exitRefused {
				t.Fatal(code, out, errText)
			}

			has(t, out, advice)
			lacks(t, out, "free of it")
		})
	}
}
