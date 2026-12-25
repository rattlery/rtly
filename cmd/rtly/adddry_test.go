package main

import (
	"os"
	"strings"
	"testing"
)

func TestAddDryRunSaysTheSameAndChangesNothing(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, leafName+"@"+ver100)

	for _, names := range [][]string{
		{libName}, {libName, majorName}, {leafName + "@" + ver200}, {leafName + "@" + ver100},
	} {
		args := append([]string{cmdAdd, flagDryRun}, names...)
		before := projectState(t)
		asJSON := mustRun(t, append(args, flagJSON)...)
		said := mustRun(t, args...)

		has(t, asJSON, `"dry_run": true`, `"added"`)

		if after := projectState(t); after != before {
			t.Fatalf("%v changed %s to %s", names, before, after)
		}

		done := mustRun(t, append([]string{cmdAdd}, names...)...)
		if strings.Replace(said, "Dry run: nothing was changed.\n", "", 1) != wouldAdd(done) {
			t.Errorf("%v: the dry run said %q and add said %q", names, said, done)
		}
	}
}

func TestAddDryRunNamesADowngradeAsOnlyPlanned(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, libName+"@"+ver110)
	mustRun(t, cmdAdd, leafName+"@"+ver110)
	writeFile(t, ".bazelrc", "")

	out := mustRun(t, cmdAdd, flagDryRun, leafName+"@"+ver100)
	has(t, out, "Would add to .bazelrc: ", "Would lock "+leafName)

	for _, done := range []string{"Added", "Locked", "Downgraded", " now "} {
		if strings.Contains(out, done) {
			t.Errorf("%q in %s", done, out)
		}
	}
}

func wouldAdd(done string) string {
	before, _, _ := strings.Cut(done, "Next: the files are in")

	return strings.NewReplacer(
		"\nAdded ", "\nWould add ", "\nLocked ", "\nWould lock ",
		"\nUpdated ", "\nWould update ", "\nDowngraded ", "\nWould downgrade ",
		" now asks for ", " would ask for ", " now has ", " would have ",
		" no longer has ", " would no longer have ",
	).Replace("\n" + before)[1:]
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

func TestVerifyWarnsAboutADependencyTheLockLacks(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, leafName)

	whole := readText(t, "rtly.lock")

	mustRun(t, cmdAdd, libName)

	warning := libName + " is in rtly.toml and not in rtly.lock, so it was not verified: run rtly lock"

	for _, text := range []string{"", whole} {
		writeFile(t, "rtly.lock", text)

		has(t, mustRun(t, cmdVerify), "Warning: "+warning+".\n")
		has(t, mustRun(t, cmdVerify, flagJSON), `"verified": `, warning)
	}

	has(t, mustRun(t, cmdVerify), "Verified 1 package.")
}
