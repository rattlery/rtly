package main

import (
	"os"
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
}
