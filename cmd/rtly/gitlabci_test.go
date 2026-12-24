package main

import (
	"os"
	"strings"
	"testing"
)

func TestInitCIUnderAGitLabName(t *testing.T) { //nolint:paralleltest // t.Chdir
	hubProject(t)
	git(t, "init", "-q")
	git(t, "config", "remote.origin.url", "git@gitlab.com:Acme/Libs/gizmos.git")

	_ = os.Remove("rattlery.json") //nolint:errcheck // the origin names the package

	code, out, errText := runCLI(t, cmdInit, "--ci", "--version", ver100, "--license", "MIT")

	said := out + errText
	if code != exitOK || !strings.Contains(out, "from a job in this project's CI") ||
		!strings.Contains(out, "push the tag v"+ver100) ||
		strings.Contains(said, "rtly link") || strings.Contains(said, "cannot be published") {
		t.Fatal(code, out, errText)
	}

	_, err := os.Stat(".gitlab-ci.yml")
	if err != nil {
		t.Fatal(err)
	}

	code, out, errText = runCLI(t, cmdInit, "--ci", "--name", "github.com/acme/gizmos")
	if code != exitOK || !strings.Contains(out, "rtly link gitlab acme/libs acme") ||
		strings.Contains(out, "from a job in this project's CI") {
		t.Fatal(code, out, errText)
	}
}
