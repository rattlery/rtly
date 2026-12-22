package main

import (
	"strings"
	"testing"
)

const lockedLib = `[[package]]
name = "acme/lib"
version = "1.0.0"
sha256 = "sha256:00"
index = 0
direct = true
`

func installLib(t *testing.T) {
	t.Helper()
	installManifest(t, "acme/lib/1.0.0", `{"license":"Apache-2.0","deps":[]}`)
}

func TestListShowsKindAndLicence(t *testing.T) { //nolint:paralleltest // t.Chdir
	t.Chdir(t.TempDir())
	writeFile(t, "rtly.lock", lockedLib)

	code, out, errText := runCLI(t, cmdList)
	if code != exitOK || !strings.Contains(out, "run rtly fetch") {
		t.Fatalf("%d %s %s", code, out, errText)
	}

	installLib(t)

	code, out, errText = runCLI(t, cmdList, flagJSON)
	if code != exitOK || !strings.Contains(out, `"license": "Apache-2.0"`) ||
		!strings.Contains(out, `"kind": "direct"`) {
		t.Fatalf("%d %s %s", code, out, errText)
	}
}
