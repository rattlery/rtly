package main

import (
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const (
	noAdvisories = `{"advisories":[]}`
	callsClaims  = `{"properties":[{"name":"sure","status":"proved","covers":"acme__lib::sure"},` +
		`{"name":"open","status":"assumed","covers":"acme__lib::open"}]}`
	callsLib = "pub fn sure() ensures { ⊤ } {}\npub fn open() ensures { ⊤ } {}\npub fn bare() {}\n"
	callsApp = "use acme__lib::{bare, open, sure};\n" +
		"fn main() {\n    sure();\n    if 1 > 0 { sure(); }\n    open();\n    bare();\n    other::run();\n    x.go();\n}\n"
)

func callsHub(t *testing.T) *fetchtest.Hub {
	t.Helper()

	served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{ver100: {
		Time: time.Time{}, Claims: callsClaims,
		Data: fetchtest.TarFiles(t, "module a\n", "{}", map[string]string{calledFile: callsLib}),
	}})
	served.Advisories = noAdvisories
	runHub(t, served)
	mustRun(t, cmdAdd, "github.com/acme/lib")
	writeFile(t, "main.rt", callsApp)

	return served
}

func TestAuditListsCallsWithoutAProvedContractFirst(t *testing.T) { //nolint:paralleltest // t.Chdir
	callsHub(t)

	lacks(t, mustRun(t, cmdAudit), "acme__lib::sure")

	out := mustRun(t, cmdAudit, flagCalls)
	has(
		t,
		out,
		"No problems found in 1 package.",
		"github.com/acme/lib@1.0.0: 2 calls with a proved contract, 2 without\n"+
			"  Function         Contract    Calls  First use\n"+
			"  acme__lib::bare  none        1      main.rt:6\n"+
			"  acme__lib::open  not proved  1      main.rt:5\n"+
			"  acme__lib::sure  proved      2      main.rt:3\n",
		"Not resolved, so not judged:\n  Name        Uses  First use\n  other::run  1     main.rt:7\n",
		"Method calls are not listed: 1 in your code, 0 with the name of a method in a locked package.",
	)

	out = mustRun(t, cmdAudit, flagCalls, flagJSON)
	has(t, out, `"function": "acme__lib::open"`, `"contract": "not proved"`, `"first": "main.rt:5"`,
		`"unresolved": 1`, `"name": "other::run"`, `"methods": 1`, `"checked": 1`)
}

func TestAuditCallsKeepsTheExitCode(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := callsHub(t)
	served.Advisories = `{"advisories":[{"id":"RTLY-1","name":"github.com/acme/lib",` +
		`"severity":"high","versions":["1.0.0"]}]}`

	for _, args := range [][]string{{cmdAudit}, {cmdAudit, flagCalls}, {cmdAudit, flagCalls, flagFix}} {
		code, out, errText := runCLI(t, args...)
		if code != exitRefused {
			t.Fatal(args, code, out, errText)
		}

		if len(args) > 1 {
			has(t, out, "acme__lib::sure")
		}
	}

	served.Advisories = noAdvisories

	freshClone(t)
	has(
		t,
		mustRun(t, cmdAudit, flagCalls),
		"github.com/acme/lib@1.0.0 is not installed",
		"  sure        2     main.rt:3\n",
	)

	code, out, _ := runCLI(t, cmdAudit, flagCalls, "--extra")
	if code != exitUsage {
		t.Fatal(code, out)
	}
}
