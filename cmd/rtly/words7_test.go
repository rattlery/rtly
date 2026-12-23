package main

import (
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestInfoListsFunctionsOnlyWhenAsked(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{ver100: {
		Time:   time.Time{},
		Data:   fetchtest.Tar(t),
		Claims: `{"properties":[{"name":"safe","status":"proved","covers":"lib::held","statement":"ensures {x}"}]}`,
	}})
	runHub(t, served)

	short := mustRun(t, cmdInfo, libName)
	has(t, short, "Functions with contracts: 1. --functions lists them.\n")

	has(t, mustRun(t, cmdInfo, libName, flagFunctions), "  lib::held: 1 of 1 proved\n")

	if strings.Contains(short, "lib::held") {
		t.Fatal(short)
	}
}

func TestBrokenManifestStopsBeforeAnyDownload(t *testing.T) { //nolint:paralleltest // t.Chdir
	t.Chdir(t.TempDir())
	writeFile(t, "rattlery.json", "{")

	for _, args := range [][]string{{"claims"}, {"publish", "--dry-run"}} {
		code, out, errText := runCLI(t, args...)
		if code == exitOK || !strings.Contains(out+errText, "rattlery.json is not valid") ||
			strings.Contains(out, "Claims:") {
			t.Error(args, code, out, errText)
		}
	}
}

func TestClaimsInAnEmptyFolderSaysThereIsNoProject(t *testing.T) { //nolint:paralleltest // t.Chdir
	t.Chdir(t.TempDir())

	out := mustRun(t, "claims")
	if strings.Count(out, "\n") != 1 || !strings.Contains(out, "there is no project in") {
		t.Fatal(out)
	}
}
