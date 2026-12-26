package main

import (
	"os"
	"strings"
	"testing"
)

func TestNewAppWritesAgentsUnlessToldNot(t *testing.T) {
	t.Chdir(t.TempDir())

	said(t, mustRun(t, cmdNew, "myapp"), agentsFile)
	said(t, readText(t, "myapp/"+agentsFile), "# myapp\n", "src/lib.rt", "rtly search json",
		"rtly init --ci", "https://rattlery.dev/install.md")

	mustRun(t, cmdNew, "tool", flagBin)
	said(t, readText(t, "tool/"+agentsFile), "Code is in src/main.rt,")

	lacks(t, mustRun(t, cmdNew, "bare", flagNoAgents), agentsFile)

	_, err := os.Stat("bare/" + agentsFile)
	if !os.IsNotExist(err) {
		t.Fatal(err)
	}

	mustRun(t, cmdNew, "github.com/acme/widgets")

	if got := readText(t, "widgets/README.md"); !strings.Contains(
		got,
		"    rtly add github.com/acme/widgets\n\nPackage page: https://rattlery.dev/packages/github.com/acme/widgets\n",
	) {
		t.Fatal(got)
	}
}
