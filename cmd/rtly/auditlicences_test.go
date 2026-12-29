package main

import (
	"os"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestLicenceExpressions(t *testing.T) {
	t.Parallel()

	const (
		gpl3      = "GPL-3.0-only"
		classpath = "GPL-2.0-only WITH Classpath-exception-2.0"
	)

	for _, tcase := range []struct {
		expression, allowed string
		want                bool
	}{
		{aLicense, aLicense, true},
		{aLicense, newLicense, false},
		{"MIT OR GPL-3.0-only", aLicense, true},
		{"GPL-3.0-only OR AGPL-3.0-only", aLicense, false},
		{"MIT AND Apache-2.0", aLicense + "|" + newLicense, true},
		{"MIT AND Apache-2.0", aLicense, false},
		{"MIT OR Apache-2.0 AND GPL-3.0-only", aLicense, true},
		{"(MIT OR Apache-2.0) AND GPL-3.0-only", aLicense, false},
		{"(MIT OR Apache-2.0) AND ISC", "MIT|ISC", true},
		{"Apache-2.0 WITH LLVM-exception", newLicense, true},
		{classpath, classpath, true},
		{"GPL-2.0-only", classpath, false},
		{"Apache-1.1+", newLicense, true},
		{"Apache-2.0+", "Apache-1.1", false},
		{"GPL-2.0-or-later", gpl3, true},
		{"GPL-2.0-only", gpl3, false},
		{gpl3, "GPL-2.0-or-later", true},
		{"LGPL-2.1-only", "GPL-2.1-only", false},
		{"BSD-3-Clause", "BSD-2-Clause", false},
		{"MIT OR", aLicense, false},
	} {
		got := licenceAllowed(strings.Split(tcase.allowed, "|"), tcase.expression)
		if got != tcase.want {
			t.Errorf("%q with %q: %v", tcase.expression, tcase.allowed, got)
		}
	}
}

func allowLicences(t *testing.T, list string) {
	t.Helper()

	served := fetchtest.NewWith(t, "acme", "lib", releasesOf(map[string][]byte{
		ver100: fetchtest.TarManifest(t, "module a\n", `{"license":"Apache-2.0"}`),
	}))
	served.Advisories = noAdvisories
	runHub(t, served)
	mustRun(t, cmdAdd, "github.com/acme/lib")

	raw, err := os.ReadFile("rtly.toml")
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, "rtly.toml", string(raw)+"allowed_licenses = "+list+"\n")
}

func TestAuditWithoutALicenceListSaysNothing(t *testing.T) { //nolint:paralleltest // t.Chdir
	callsHub(t)
	freshClone(t)

	lacks(t, mustRun(t, cmdAudit), "licen")
	lacks(t, mustRun(t, cmdAudit, flagJSON), "license_warnings")
}

func TestAuditNamesALicenceNotOnTheList(t *testing.T) { //nolint:paralleltest // t.Chdir
	allowLicences(t, `["ISC"]`)

	has(t, mustRun(t, cmdAudit), "Warning: github.com/acme/lib@1.0.0 has licence Apache-2.0, "+
		"which allowed_licenses in rtly.toml does not accept\n")
	has(t, mustRun(t, cmdAudit, flagJSON), "\"license_warnings\": [", `"license": "Apache-2.0"`)
}

func TestAuditAcceptsAListedLicence(t *testing.T) { //nolint:paralleltest // t.Chdir
	allowLicences(t, `["MIT", "Apache-2.0"]`)

	lacks(t, mustRun(t, cmdAudit), "Warning")
	has(t, mustRun(t, cmdAudit, flagJSON), `"license_warnings": []`)
}

func TestAuditNamesAMissingLicence(t *testing.T) { //nolint:paralleltest // t.Chdir
	allowLicences(t, `["MIT"]`)
	freshClone(t)

	has(
		t,
		mustRun(t, cmdAudit),
		"Warning: github.com/acme/lib@1.0.0 has no known licence, as it is not installed: run rtly fetch\n",
	)
	has(t, mustRun(t, cmdAudit, flagJSON), `"license": ""`)
}

func TestAuditRefusesABadLicenceEntry(t *testing.T) { //nolint:paralleltest // t.Chdir
	allowLicences(t, `["Apache 2"]`)

	code, out, errText := runCLI(t, cmdAudit)
	if code == exitOK || !strings.Contains(errText, `allowed_licenses holds SPDX ids`) ||
		!strings.Contains(errText, `not "Apache 2"`) {
		t.Fatalf("code %d, out %q, err %q", code, out, errText)
	}
}
