package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSBOMAndLicences(t *testing.T) { //nolint:paralleltest // t.Chdir
	t.Chdir(t.TempDir())
	writeFile(t, "rtly.lock", lockedLib)
	installLib(t)

	code, out, errText := runCLI(t, cmdSBOM)

	var doc sbom

	if code != exitOK || json.Unmarshal([]byte(out), &doc) != nil || len(doc.Components) != 1 ||
		doc.Components[0].Purl != "pkg:generic/acme/lib@1.0.0" ||
		doc.Components[0].Licenses[0].Expression != "Apache-2.0" || len(doc.Dependencies) != 2 {
		t.Fatal(code, out, errText)
	}

	code, out, errText = runCLI(t, cmdLicenses)
	if code != exitOK || !strings.Contains(out, "Apache-2.0\n  acme/lib 1.0.0") {
		t.Fatal(code, out, errText)
	}
}
