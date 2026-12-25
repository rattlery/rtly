package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
)

const leafPkgs = ".rtly/pkgs/github.com/acme/leaf/"

func TestTreeSaysAnExtraNameIsIgnored(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, lib100)

	code, out, errText := runCLI(t, cmdTree, leafName)
	if code != exitOK {
		t.Fatal(code, errText)
	}

	has(t, out+errText, leafName+" was ignored", libName)
}

func TestAChangeDeletesOnlyUntouchedOldVersions(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, leafName+"@"+ver100)
	mustRun(t, cmdAdd, leafName+"@"+ver110)

	_, err := os.Stat(leafPkgs + ver100)
	if !os.IsNotExist(err) {
		t.Fatal("the old version stayed", err)
	}

	put(t, leafPkgs+ver110+"/mine.txt", "mine")

	out := mustRun(t, cmdAdd, leafName+"@"+ver200)
	has(t, out, "kept "+leafPkgs+ver110)

	_, err = os.Stat(leafPkgs + ver110 + "/mine.txt")
	if err != nil {
		t.Fatal(err)
	}
}

func TestAddNamesADowngradeAndAnUnchangedPackage(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, leafName+"@"+ver110)
	has(t, mustRun(t, cmdAdd, leafName+"@"+ver110), "Already added "+leafName)

	out := mustRun(t, cmdAdd, leafName+"@"+ver100)
	has(t, out, "Locked "+leafName, "Downgraded "+leafName+" 1.1.0 to 1.0.0")

	if strings.Contains(out, "Added "+leafName) {
		t.Fatal(out)
	}
}

func TestNewAsksForTheLicenceThroughTheOutputWrappers(t *testing.T) {
	t.Parallel()

	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = null.Close() }) //nolint:errcheck // only read

	if !isConsole(say.Safe(painter{out: null})) || isConsole(replyInto(null, map[string]any{})) {
		t.Fatal("a wrapped console is one, a JSON reply is not")
	}
}

func TestNewProjectFilesGiveACommandAndTheStepBeforeBazel(t *testing.T) {
	t.Chdir(t.TempDir())
	mustRun(t, cmdNew, "github.com/acme/widgets")

	agents := readText(t, "widgets/AGENTS.md")
	if strings.Index(agents, "rtly toolchain install") > strings.Index(agents, "bazel build") {
		t.Fatal(agents)
	}

	has(t, readText(t, "widgets/README.md"), "rtly add github.com/acme/widgets")
}

func TestFetchLockedSaysOutOfDateOnce(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, leafName+"@"+ver200)
	writeFile(t, "rtly.toml", "dependencies = [\"github.com/acme/leaf@^1.0.0\"]\n")

	err := os.RemoveAll(".rtly/pkgs")
	if err != nil {
		t.Fatal(err)
	}

	code, out, errText := runCLI(t, cmdFetch, flagLocked)
	if said := strings.Count(out+errText, "out of date"); code == exitOK || said != 1 {
		t.Fatal(code, out, errText)
	}
}

func TestJSONBeforeTheCommandWorks(t *testing.T) {
	t.Chdir(t.TempDir())
	has(t, mustRun(t, flagJSON, cmdList), "{")
}

func TestBuildPointsAtBazel(t *testing.T) {
	t.Parallel()

	_, _, errText := runCLI(t, "build")
	has(t, errText, "bazel build //...", "antt")
}

func TestOutdatedSaysHowToTakeLatest(t *testing.T) {
	t.Parallel()

	got := outdatedHint([]outdatedRow{
		{name: "", current: "", wanted: ver100, latest: ver200, kind: "", note: ""},
	})
	has(t, got, "Wanted is", "rtly update --latest")
}

func TestACutDescriptionIsMarked(t *testing.T) {
	t.Parallel()

	cut := strings.Repeat("a", pack.MaxDescription)
	if shownDescription(cut) != cut+"..." || shownDescription("a   b") != "a b" {
		t.Fatal(shownDescription("a   b"))
	}
}

func TestClientWarningsComeAfterTheResults(t *testing.T) {
	t.Parallel()

	var said strings.Builder

	client, err := newFetch(env{ //nolint:exhaustruct_v5 // only the hub and writers are read
		client: hub.New(), stdout: io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}

	client.Warnings = &said
	release := warnAfter(client)

	say.Printf(client.Warnings, "late")

	if said.Len() != 0 {
		t.Fatal(said.String())
	}

	release()
	has(t, said.String(), "late")
}
