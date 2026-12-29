package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func twoVersions(t *testing.T) {
	t.Helper()

	releases := map[string]fetchtest.Release{}
	for _, version := range []string{"0.3.0", "0.4.0"} {
		releases[version] = fetchtest.Release{
			Time: time.Time{}, Claims: provedClaims,
			Data: fetchtest.TarWith(t, "module m"+version+"\n"),
		}
	}

	served := fetchtest.NewWith(t, "acme", "lib", releases)
	served.AddPackage(t, "acme", "other", map[string][]byte{ver100: fetchtest.Tar(t)})
	runHub(t, served)
}

func TestUpdateDoesNotDenyWhatItHeldBack(t *testing.T) { //nolint:paralleltest // t.Chdir
	twoVersions(t)
	mustRun(t, cmdAdd, libName+"@^0.3.0")

	out := mustRun(t, cmdUpdate)
	if strings.Contains(out, "Up to date") || strings.Contains(out, "Nothing to install") ||
		!strings.Contains(out, libName+" stays at 0.3.0 (rtly.toml: ^0.3.0). To take 0.4.0: ") {
		t.Fatal(out)
	}

	out = mustRun(t, cmdUpdate, flagDryRun, flagJSON)
	if !strings.Contains(out, `"held_back"`) || !strings.Contains(out, `"latest": "0.4.0"`) {
		t.Fatal(out)
	}
}

func TestFetchInstallsAndVendorPrunes(t *testing.T) { //nolint:paralleltest // t.Chdir
	twoVersions(t)
	mustRun(t, cmdAdd, libName+"@0.3.0")
	mustRun(t, "vendor")

	err := os.RemoveAll(".rtly")
	if err != nil {
		t.Fatal(err)
	}

	out := mustRun(t, cmdFetch)
	if strings.Contains(out, "Added ") ||
		!strings.Contains(out, "Installed github.com/acme/lib@0.3.0") {
		t.Fatal(out)
	}

	mustRun(t, cmdAdd, libName+"@0.4.0")

	out = mustRun(t, "vendor")

	found, err := filepath.Glob(filepath.Join(fetch.VendorPath, strings.Repeat("?", 64)))
	if err != nil || len(found) != 1 || !strings.Contains(out, "no longer names: 1.") {
		t.Fatal(found, out, err)
	}
}

func TestAddOutsideBazelSaysNextOnce(t *testing.T) { //nolint:paralleltest // t.Chdir
	twoVersions(t)

	out := mustRun(t, cmdAdd, libName, "github.com/acme/other")
	if strings.Count(out, "Next:") != 1 || !strings.Contains(out, "rtly new") {
		t.Fatal(out)
	}
}

func TestAddNamedTwiceTakesTheLastAndNamesAPin(t *testing.T) { //nolint:paralleltest // t.Chdir
	twoVersions(t)

	out := mustRun(t, cmdAdd, libName+"@0.4.0", libName+"@0.3.0")
	if strings.Contains(out, "Added github.com/acme/lib@0.4.0") ||
		!strings.Contains(out, "takes the last") ||
		!strings.Contains(out, `rtly add "github.com/acme/lib@^0.3.0"`) {
		t.Fatal(out)
	}
}

func TestWrongSpecsGetAUsableHint(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]string{
		"github.com/acme/lib==1.0.0": "is written github.com/acme/lib@1.0.0",
		"Acme/Lib":                   "in full, github.com/acme/lib",
		"github.com/acme/lib@v1.0.0": "write github.com/acme/lib@1.0.0",
		"github.com/acme/lib@banana": "such as 1.2.0",
	} {
		_, err := fetch.ParseSpec(text)
		if err == nil || !strings.Contains(err.Error(), want) ||
			strings.Contains(err.Error(), "^banana") {
			t.Error(text, err)
		}
	}
}

func TestDiskErrorsAreNotTheHubAndBrokenTomlIsUsage(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "plain", "")

	_, err := os.Open(filepath.Join("plain", "below"))
	if err == nil || exitCode(err, exitRefused) != exitRefused {
		t.Fatal(err)
	}

	writeFile(t, "rtly.lock", lockedLib)
	writeFile(t, "rtly.toml", "dependencies = [\n")

	code, _, errText := runCLI(t, "list")
	if code != exitUsage || strings.Contains(errText, "read config") {
		t.Fatal(code, errText)
	}
}
