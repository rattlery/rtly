package main

import (
	"os"
	"strings"
	"testing"
)

const addedIgnore = "Added to .bazelignore: "

func TestCommandsKeepInstalledPackagesOutOfBazel(t *testing.T) { //nolint:paralleltest // t.Chdir
	leafHub(t)
	writeFile(t, ".bazelignore", "node_modules")

	out := mustRun(t, cmdAdd, "--dry-run", "github.com/acme/leaf@"+ver100)
	if strings.Contains(out, ".bazelignore") || readText(t, ".bazelignore") != "node_modules" {
		t.Fatal(out)
	}

	out = mustRun(t, cmdAdd, "github.com/acme/leaf@"+ver100)
	if !strings.Contains(out, addedIgnore+".rtly\n") {
		t.Fatal(out)
	}

	out = mustRun(t, cmdVendor)
	if !strings.Contains(out, addedIgnore+"vendor/rtly\n") {
		t.Fatal(out)
	}

	out = mustRun(t, cmdFetch)
	if strings.Contains(out, ".bazelignore") ||
		readText(t, ".bazelignore") != "node_modules\n.rtly\nvendor/rtly\n" {
		t.Fatal(out, readText(t, ".bazelignore"))
	}
}

func TestFetchGivesAnOlderProjectTheIgnoreLine(t *testing.T) { //nolint:paralleltest // t.Chdir
	leafHub(t)
	mustRun(t, cmdAdd, "github.com/acme/leaf@"+ver100)

	err := os.Remove(".bazelignore")
	if err != nil {
		t.Fatal(err)
	}

	out := mustRun(t, cmdFetch)
	if !strings.Contains(out, addedIgnore+".rtly\n") || readText(t, ".bazelignore") != ".rtly\n" {
		t.Fatal(out)
	}
}

func TestNoBazelignoreOutsideBazel(t *testing.T) { //nolint:paralleltest // t.Chdir
	leafHub(t)

	err := os.Remove("MODULE.bazel")
	if err != nil {
		t.Fatal(err)
	}

	mustRun(t, cmdAdd, "github.com/acme/leaf@"+ver100)

	_, err = os.Stat(".bazelignore")
	if !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestRemoveNamesTheBuildLine(t *testing.T) { //nolint:paralleltest // t.Chdir
	leafHub(t)
	mustRun(t, cmdAdd, "github.com/acme/leaf@"+ver100)
	writeFile(t, buildBazel, "# \"@rtly_github.com_acme_leaf//:old\"\n"+
		"deps = [\"@rtly_github.com_acme_leaf//:leaf\"]\n")

	out := mustRun(t, cmdRemove, "github.com/acme/leaf")
	want := "Warning: BUILD.bazel line 2 still uses \"@rtly_github.com_acme_leaf//:leaf\": " +
		"take it out, or bazel fails.\n"

	if !strings.Contains(out, want) || strings.Contains(out, "//:old") {
		t.Fatal(out)
	}
}

func TestNewPinsBazelAndLeavesModesToTheUmask(t *testing.T) {
	t.Chdir(t.TempDir())
	mustRun(t, cmdNew, "github.com/acme/widgets")

	if got := readText(t, "widgets/.bazelversion"); got != "9.3.1\n" {
		t.Fatal(got)
	}

	if got := readText(t, "widgets/.bazelignore"); got != ".rtly\n" {
		t.Fatal(got)
	}

	err := os.WriteFile("probe", nil, 0o666)
	if err != nil {
		t.Fatal(err)
	}

	probe, err := os.Stat("probe")
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"widgets/MODULE.bazel", "widgets/rattlery.json"} {
		info, err := os.Stat(name)
		if err != nil || info.Mode() != probe.Mode() {
			t.Fatal(name, info, err)
		}
	}
}
