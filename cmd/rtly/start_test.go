package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/constraint"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestInitInAnEmptyFolderNamesRtlyNew(t *testing.T) { //nolint:paralleltest // t.Chdir
	oneHub(t)

	for _, args := range [][]string{{cmdInit}, {cmdInit, flagCI}} {
		code, out, errText := runCLI(t, args...)
		if code != exitUnsupported && code != exitRefused ||
			!strings.Contains(out+errText, "rtly new <github.com/owner/name>") {
			t.Fatal(args, code, errText)
		}
	}
}

func TestAddWritesACaretAndUpdateStaysInside(t *testing.T) { //nolint:paralleltest // t.Chdir
	releases := map[string]fetchtest.Release{}
	for _, version := range []string{"0.3.0", "0.3.1", "0.4.0"} {
		releases[version] = fetchtest.Release{
			Time: time.Time{}, Claims: provedClaims,
			Data: fetchtest.TarWith(t, "module m"+version+"\n"),
		}
	}

	runHub(t, fetchtest.NewWith(t, "acme", "lib", releases))
	mustRun(t, cmdAdd, libName)
	wantToml(t, "\"github.com/acme/lib\"]")

	if constraint.Match("^0.4.0", "0.5.0") {
		t.Fatal("a caret below 1.0 must keep the minor")
	}

	mustRun(t, cmdAdd, libName+"@0.3.0")

	err := config.SetRange(".", libName, "^0.3.0")
	if err != nil {
		t.Fatal(err)
	}

	out := mustRun(t, cmdUpdate)
	if !strings.Contains(out, "0.3.0 to 0.3.1") ||
		!strings.Contains(out, "0.4.0 is outside the range ^0.3.0: rtly update --latest "+libName) {
		t.Fatal(out)
	}

	writeFile(t, "rtly.toml", "dependencies = [\"github.com/acme/lib\"]\n")

	out = mustRun(t, cmdUpdate)
	if !strings.Contains(out, "0.3.1 to 0.4.0") {
		t.Fatal("a line without a range takes the newest:", out)
	}

	wantToml(t, "\"github.com/acme/lib\"]")
}

func wantToml(t *testing.T, want string) {
	t.Helper()

	got, err := os.ReadFile("rtly.toml")
	if err != nil || !strings.Contains(string(got), want) {
		t.Fatal(want, string(got), err)
	}
}

func TestPipWordsAndTyposGetAHint(t *testing.T) {
	t.Parallel()

	for word, want := range map[string]string{
		"instal": "\"install\"", "freeze": "rtly list", "-v": "rtly version",
	} {
		code, _, errText := runCLI(t, word)
		if code != exitUsage || !strings.Contains(errText, want) {
			t.Error(word, code, errText)
		}
	}
}

func TestHelpNamesWhatInitAndInfoDo(t *testing.T) {
	t.Parallel()

	_, out, _ := runCLI(t, cmdHelp, cmdInit)
	if !strings.Contains(out, "  5  ") {
		t.Error(out)
	}

	_, out, _ = runCLI(t, cmdHelp, cmdInfo)
	if !strings.Contains(out, "Files: writes nothing in this folder") {
		t.Error(out)
	}
}

func TestTrustLineIsTheTierMinTierCompares(t *testing.T) {
	t.Parallel()

	done := standing{Proof: "", Trust: viaCI, Recheck: wordRechecked, Note: ""}
	if got := shownTrust("ci-built", done); got != "re-checked" {
		t.Errorf("re-checked shows as %q", got)
	}

	if got := shownTrust("", standingOf(tierProved, "", nil)); got != wordUnknown {
		t.Errorf("no tier shows as %q", got)
	}
}

func TestTrustTierUsesTheSitesWord(t *testing.T) {
	t.Parallel()

	check := &hubRecheck{Status: recheckDone} //nolint:exhaustruct_v5 // status only
	rechecked := standingOf(tierProved, viaCI, check)

	if got := shownTier("ci-built", rechecked); got != "re-checked" {
		t.Error(got)
	}

	if got := shownTier("ci-built", standingOf(tierProved, viaCI, nil)); got != "ci-built" {
		t.Error(got)
	}
}

func TestNewStarterHasAProvedContractAndAGitignore(t *testing.T) {
	t.Chdir(t.TempDir())
	mustRun(t, cmdNew, "github.com/acme/widgets")

	for path, want := range map[string]string{
		"widgets/src/lib.rt":      "ensures { result ≤ 65535 }",
		"widgets/proofs/Lib.antt": "default_tactic",
		"widgets/.gitignore":      ".rtly/",
	} {
		got, err := os.ReadFile(path) //nolint:gosec // the test project
		if err != nil || !strings.Contains(string(got), want) {
			t.Error(path, string(got), err)
		}
	}
}
