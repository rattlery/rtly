package main

import (
	"os"
	"strings"
	"testing"
)

func TestAddDryRunSaysTheSameAndChangesNothing(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, leafName+"@"+ver100)

	for _, names := range [][]string{{libName}, {libName, majorName}, {leafName + "@" + ver200}} {
		args := append([]string{cmdAdd, flagDryRun}, names...)
		before := projectState(t)
		asJSON := mustRun(t, append(args, flagJSON)...)
		said := mustRun(t, args...)

		has(t, asJSON, `"dry_run": true`, `"added"`)

		if after := projectState(t); after != before {
			t.Fatalf("%v changed %s to %s", names, before, after)
		}

		done := mustRun(t, append([]string{cmdAdd}, names...)...)
		if said != wouldAdd(done)+"Dry run: nothing was changed.\n" {
			t.Errorf("%v: the dry run said %q and add said %q", names, said, done)
		}
	}
}

func wouldAdd(done string) string {
	before, _, _ := strings.Cut(done, "Next: the files are in")

	return strings.NewReplacer("\nAdded ", "\nWould add ", "\nLocked ", "\nWould lock ").
		Replace("\n" + before)[1:]
}

func TestAddDryRunStartsNoProject(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)

	before := projectState(t)

	mustRun(t, cmdAdd, flagDryRun, libName)

	code, _, _ := runCLI(t, cmdAdd, flagDryRun, libName, "github.com/acme/missing")
	if code != exitRefused {
		t.Errorf("a missing package: code %d", code)
	}

	_, err := os.Stat(".rtly")
	if after := projectState(t); after != before || !os.IsNotExist(err) {
		t.Errorf("changed %s to %s, .rtly: %v", before, after, err)
	}
}

func TestVerifyFailsOnALockThatLacksADependency(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, leafName)

	whole := readText(t, "rtly.lock")

	mustRun(t, cmdAdd, libName)

	for _, text := range []string{"", whole} {
		writeFile(t, "rtly.lock", text)

		code, out, errText := runCLI(t, cmdVerify)
		if code != exitRefused || strings.Contains(out, "nothing to verify") ||
			!strings.Contains(errText, libName+" is in rtly.toml and not in rtly.lock") {
			t.Errorf("code %d, out %q, err %q", code, out, errText)
		}
	}
}
