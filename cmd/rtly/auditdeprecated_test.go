package main

import (
	"slices"
	"strings"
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

//nolint:paralleltest // t.Chdir
func TestAuditFixEndsAsTheNextAuditDoes(t *testing.T) {
	for _, args := range [][]string{{cmdAudit, flagFix}, {cmdAudit, flagFix, flagJSON}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			served := fetchtest.NewWith(t, "acme", "lib", releasesOf(map[string][]byte{
				ver100: fetchtest.TarWith(t, "a\n"),
			}))
			served.Advisories = noAdvisories
			runHub(t, served)
			mustRun(t, cmdAdd, "github.com/acme/lib")
			served.AddPackage(
				t,
				"acme",
				"lib",
				map[string][]byte{ver110: fetchtest.TarWith(t, "b\n")},
			)

			served.Advisories = `{"advisories":[{"id":"RTLY-1","name":"github.com/acme/lib",` +
				`"severity":"high","versions":["1.0.0"]}]}`
			served.Package = `{"deprecated":{"message":"unmaintained"},"versions":[]}`

			fixCode, fixOut, fixErr := runCLI(t, args...)
			nextCode, nextOut, nextErr := runCLI(t, slices.DeleteFunc(slices.Clone(args),
				func(arg string) bool { return arg == flagFix })...)

			if fixCode != exitRefused || nextCode != exitRefused {
				t.Fatal(fixCode, fixOut, fixErr, nextCode, nextOut, nextErr)
			}

			const last = "1 of 1 package in rtly.lock with problems: update or replace"

			if !slices.Contains(args, flagJSON) {
				has(t, fixErr, last)
				has(t, nextErr, last)

				return
			}

			has(t, fixOut, last)
			has(t, nextOut, last)
			has(t, fixOut, `"version": "1.1.0"`)
			lacks(t, fixOut, `"fixed"`)
		})
	}
}
