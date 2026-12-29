package main

import "testing"

const (
	auditClean = "No problems found in 1 package.\n"
	auditPlain = "No problems found in 1 package.\n" +
		"\n" +
		"github.com/acme/lib@1.0.0: 2 calls with a proved contract, 2 without\n" +
		"  Function         Contract    Calls  First use\n" +
		"  acme__lib::bare  none        1      main.rt:6\n" +
		"  acme__lib::open  not proved  1      main.rt:5\n" +
		"  acme__lib::sure  proved      2      main.rt:3\n" +
		"\n" +
		"Not resolved, so not judged:\n" +
		"  Name        Uses  First use\n" +
		"  other::run  1     main.rt:7\n" +
		"\n" +
		"Method calls are not listed: 1 in your code, 0 with the name of a method in a " +
		"locked package.\n"
	auditJSON = "{\n" +
		"  \"calls\": {\n" +
		"    \"methods\": 1,\n" +
		"    \"methods_named_as_in_packages\": 0,\n" +
		"    \"packages\": [\n" +
		"      {\n" +
		"        \"name\": \"github.com/acme/lib\",\n" +
		"        \"version\": \"1.0.0\",\n" +
		"        \"functions\": [\n" +
		"          {\n" +
		"            \"function\": \"acme__lib::bare\",\n" +
		"            \"contract\": \"none\",\n" +
		"            \"first\": \"main.rt:6\",\n" +
		"            \"calls\": 1\n" +
		"          },\n" +
		"          {\n" +
		"            \"function\": \"acme__lib::open\",\n" +
		"            \"contract\": \"not proved\",\n" +
		"            \"first\": \"main.rt:5\",\n" +
		"            \"calls\": 1\n" +
		"          },\n" +
		"          {\n" +
		"            \"function\": \"acme__lib::sure\",\n" +
		"            \"contract\": \"proved\",\n" +
		"            \"first\": \"main.rt:3\",\n" +
		"            \"calls\": 2\n" +
		"          }\n" +
		"        ]\n" +
		"      }\n" +
		"    ],\n" +
		"    \"unresolved\": 1,\n" +
		"    \"unresolved_uses\": [\n" +
		"      {\n" +
		"        \"name\": \"other::run\",\n" +
		"        \"first\": \"main.rt:7\",\n" +
		"        \"uses\": 1\n" +
		"      }\n" +
		"    ]\n" +
		"  },\n" +
		"  \"checked\": 1,\n" +
		"  \"findings\": [],\n" +
		"  \"notes\": []\n" +
		"}\n"
	auditNoRecheck = "No problems found in 1 package.\n" +
		"Warning: could not read the re-check of github.com/acme/lib@1.0.0: verification " +
		"failed: log index 999 is beyond the checkpoint\n" +
		"\n" +
		"github.com/acme/lib@1.0.0: 2 calls with a proved contract, 2 without\n" +
		"  Function         Contract    Calls  First use\n" +
		"  acme__lib::bare  none        1      main.rt:6\n" +
		"  acme__lib::open  not proved  1      main.rt:5\n" +
		"  acme__lib::sure  proved      2      main.rt:3\n" +
		"\n" +
		"Not resolved, so not judged:\n" +
		"  Name        Uses  First use\n" +
		"  other::run  1     main.rt:7\n" +
		"\n" +
		"Method calls are not listed: 1 in your code, 0 with the name of a method in a " +
		"locked package.\n"
	auditNoClaims = "No problems found in 1 package.\n" +
		"Warning: could not read the claims of github.com/acme/lib@1.0.0: the hub has no " +
		"claims file for github.com/acme/lib@1.0.0, so its claims cannot be checked " +
		"against the log\n" +
		"\n" +
		"github.com/acme/lib@1.0.0: 0 calls with a proved contract, 4 without\n" +
		"  Function         Contract   Calls  First use\n" +
		"  acme__lib::bare  not known  1      main.rt:6\n" +
		"  acme__lib::open  not known  1      main.rt:5\n" +
		"  acme__lib::sure  not known  2      main.rt:3\n" +
		"\n" +
		"Not resolved, so not judged:\n" +
		"  Name        Uses  First use\n" +
		"  other::run  1     main.rt:7\n" +
		"\n" +
		"Method calls are not listed: 1 in your code, 0 with the name of a method in a " +
		"locked package.\n"
)

func TestAuditCallsOutputToTheByte(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := callsHub(t)
	same := func(wantOut, wantErr string, args ...string) {
		t.Helper()

		code, out, errText := runCLI(t, args...)
		if code != 0 || out != wantOut || errText != wantErr {
			t.Fatalf("%v: %d %q %q", args, code, out, errText)
		}
	}

	same(auditPlain, "", cmdAudit, flagCalls)
	same(auditJSON, auditClean, cmdAudit, flagCalls, flagJSON)

	served.Package = `{"versions":[{"version":"1.0.0","recheck":{"log_index":999}}]}`

	same(auditNoRecheck, "", cmdAudit, flagCalls)

	served.Package = ""
	served.DropClaims("acme/lib", ver100)
	same(auditNoClaims, "", cmdAudit, flagCalls)
}
