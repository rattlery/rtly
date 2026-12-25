package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func spaceOut(t *testing.T) {
	t.Helper()

	flat, err := os.ReadFile("rattlery.json")
	if err != nil {
		t.Fatal(err)
	}

	var spaced bytes.Buffer

	err = json.Indent(&spaced, flat, "", "  ")
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, "rattlery.json", spaced.String())
}

func TestPublishAndDoctorReadASpacedManifest(t *testing.T) { //nolint:paralleltest // t.Chdir
	dryProject(t)
	put(t, "rattlery.json", manifestText(t, anyName, anyVersion))
	spaceOut(t)

	out := mustRun(t, cmdPublish, flagDryRun)
	if !strings.Contains(out, anyName) || !strings.Contains(out, "nothing was sent") {
		t.Fatal(out)
	}

	_, out, errOut := runCLI(t, cmdDoctor, flagPublish)
	if strings.Contains(out+errOut, "not valid") {
		t.Fatal(out, errOut)
	}
}

func TestInitKeepsWhatASpacedManifestStates(t *testing.T) { //nolint:paralleltest // t.Chdir
	toolchainHub(t)
	mustRun(t, cmdInit, "--name", anyName, "--description", "Kept words.", "--license", "MIT")
	spaceOut(t)
	mustRun(t, cmdInit)

	raw, err := os.ReadFile("rattlery.json")
	if err != nil || !strings.Contains(string(raw), `"description":"Kept words."`) {
		t.Fatal(string(raw), err)
	}
}

func TestAnOldTagCheckIsNamedBeforeTheTag(t *testing.T) { //nolint:paralleltest // t.Chdir
	dryProject(t)
	put(t, "rattlery.json", manifestText(t, anyName, anyVersion))
	put(t, ".github/workflows/rattlery.yml",
		`version="$(sed -n 's/.*"version":"\([^"]*\)".*/\1/p' rattlery.json)"`+"\n")

	out := mustRun(t, cmdPublish, flagDryRun)
	if strings.Contains(out, "run rtly init --ci first") {
		t.Fatal(out)
	}

	spaceOut(t)

	for _, args := range [][]string{{cmdPublish, flagDryRun}, {cmdDoctor, flagPublish}} {
		_, out, errOut := runCLI(t, args...)
		if !strings.Contains(out+errOut, "run rtly init --ci first") {
			t.Fatal(args, out, errOut)
		}
	}
}
