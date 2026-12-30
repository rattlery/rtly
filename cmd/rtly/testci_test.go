package main

import (
	"os"
	"strings"
	"testing"
)

func TestInitCIWritesTheTestWorkflowOnce(t *testing.T) { //nolint:paralleltest // t.Chdir
	hubProject(t)
	git(t, "init", "-q")
	git(t, "config", "remote.origin.url", "git@github.com:acme/gizmos.git")

	_ = os.Remove("rattlery.json") //nolint:errcheck // the origin names the package

	code, out, errText := runCLI(t, cmdInit, "--ci", "--version", ver100, "--license", "MIT")
	if code != exitOK || !strings.Contains(out, "rtly-test.yml: it runs the tests") ||
		!strings.Contains(out, "you can delete the file") {
		t.Fatal(code, out, errText)
	}

	code, out, errText = runCLI(t, cmdInit, "--ci")
	if code != exitOK || strings.Contains(out, "rtly-test") {
		t.Fatal(code, out, errText)
	}

	err := os.Remove(".github/workflows/rtly-test.yml")
	if err != nil {
		t.Fatal(err)
	}

	code, out, errText = runCLI(t, cmdInit, "--ci")
	if code != exitOK || !strings.Contains(out, "rtly-test.yml") {
		t.Fatal(code, out, errText)
	}
}
