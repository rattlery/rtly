package main

import (
	"strings"
	"testing"
)

const acmeWidgets = "github.com/acme/widgets"

func TestInitAgentsWritesOnceAndNeverChanges(t *testing.T) {
	t.Chdir(t.TempDir())

	err := writeNew("src/main.rt", "")
	if err != nil {
		t.Fatal(err)
	}

	said(t, mustRun(t, cmdInit, flagAgents), "Wrote "+agentsFile)
	said(
		t,
		readText(t, agentsFile),
		"Code is in src/main.rt,",
		"## Share a library from this project",
	)

	writeFile(t, agentsFile, "mine\n")
	said(t, mustRun(t, cmdInit, flagAgents), "nothing changed", "rtly init --ci")

	if got := readText(t, agentsFile); got != "mine\n" {
		t.Fatal(got)
	}
}

func TestInitAgentsForAPackage(t *testing.T) {
	t.Chdir(t.TempDir())

	writeFile(t, "rattlery.json", `{"name":"github.com/acme/widgets"}`)
	mustRun(t, cmdInit, flagAgents)

	got := readText(t, agentsFile)
	said(t, got, "# "+acmeWidgets+"\n", "rattlery.json describes the package", "## Publish")

	if strings.Contains(got, "src/lib.rt") {
		t.Fatal(got)
	}
}

func TestInitNamesAgentsOnlyWithoutOne(t *testing.T) {
	t.Chdir(t.TempDir())

	mustRun(t, cmdNew, "widgets", flagNoAgents)
	t.Chdir("widgets")

	args := []string{
		cmdInit, flagName, acmeWidgets, flagDescription, "A library.",
		flagLicense, newLicense, flagToolchain, "sha256:" + strings.Repeat("a", 64),
	}

	said(t, mustRun(t, args...), agentsHint)

	writeFile(t, agentsFile, "mine\n")
	lacks(t, mustRun(t, args...), agentsHint)
}
