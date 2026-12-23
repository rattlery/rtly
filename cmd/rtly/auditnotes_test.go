package main

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestAuditNamesAContractThatPromisesNothing(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := settleHub(t)
	source := map[string]string{"src/weak.rt": "fn f(n: u64) -> u64 ensures { true } { n }\n"}
	releases := releasesOf(
		map[string][]byte{ver100: fetchtest.TarFiles(t, "module w\n", "{}", source)},
	)
	release := releases[ver100]
	release.Claims = `{"properties":[{"name":"f","status":"proved","covers":"low::f",` +
		`"statement":"ensures { true }"}]}`
	releases[ver100] = release
	served.AddReleases(t, "github.com/acme/weak", releases)
	mustRun(t, cmdAdd, "github.com/acme/weak@1.0.0")

	note := "Note: github.com/acme/weak@1.0.0: low::f has a weak proof: an ensures is always true (true)\n"

	code, out, errText := runCLI(t, cmdAudit)
	if code != exitOK || !strings.Contains(out, "No problems found") ||
		!strings.Contains(out, note) {
		t.Fatalf("code %d, out %q, err %q", code, out, errText)
	}

	code, out, errText = runCLI(t, cmdAudit, flagJSON)
	if code != exitOK ||
		!strings.Contains(out, `"github.com/acme/weak@1.0.0: low::f has a weak proof`) {
		t.Fatalf("code %d, out %q, err %q", code, out, errText)
	}

	served.DropClaims("github.com/acme/weak", ver100)
	freshClone(t)

	_, out, _ = runCLI(t, cmdAudit)
	if !strings.Contains(out, "github.com/acme/weak@1.0.0: not installed") {
		t.Fatalf("out %q", out)
	}
}
