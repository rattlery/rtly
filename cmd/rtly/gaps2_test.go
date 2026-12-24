package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/pack"
)

func TestTreePrintsJSON(t *testing.T) { //nolint:paralleltest // t.Chdir
	updateFixture(t, 200*time.Hour, provedClaims)

	code, out, _ := runCLI(t, cmdTree, flagJSON)

	var tree struct {
		Packages []treeJSON `json:"packages"`
	}

	err := json.Unmarshal([]byte(out), &tree)
	if code != exitOK || err != nil || len(tree.Packages) != 1 ||
		tree.Packages[0].Name != libName || !tree.Packages[0].Direct || tree.Packages[0].Needs == nil {
		t.Fatalf("%d %q %v", code, out, err)
	}
}

func TestWhyPrintsJSON(t *testing.T) { //nolint:paralleltest // t.Chdir
	updateFixture(t, 200*time.Hour, provedClaims)

	code, out, _ := runCLI(t, cmdWhy, libName, flagJSON)

	var why whyJSON

	err := json.Unmarshal([]byte(out), &why)
	if code != exitOK || err != nil || why.Package != libName || !why.Direct || why.Paths == nil {
		t.Fatalf("%d %q %v", code, out, err)
	}

	code, _, _ = runCLI(t, cmdWhy, flagJSON)
	if code != exitUsage {
		t.Fatalf("code %d", code)
	}
}

func TestOutdatedJSONShape(t *testing.T) { //nolint:paralleltest // t.Chdir
	client, out, _ := updateFixture(t, 200*time.Hour, assumedClaims)

	got, err := loadGraph()
	if err != nil {
		t.Fatal(err)
	}

	row, found, err := outdatedRowFor(
		context.Background(),
		client,
		&got,
		got.Nodes[libName],
	)
	if err != nil || !found {
		t.Fatalf("%v %v", found, err)
	}

	out.Reset()

	err = printJSON(out, outdatedAsJSON([]outdatedRow{row}))
	if err != nil || !strings.Contains(out.String(), `"latest": "1.1.0"`) ||
		!strings.Contains(out.String(), `"kind": "direct"`) {
		t.Fatalf("%v %q", err, out.String())
	}
}

func TestDiffJSONShape(t *testing.T) { //nolint:paralleltest // t.Chdir
	client, out, _ := updateFixture(t, 200*time.Hour, assumedClaims)
	spec := fetch.Spec{Owner: keyOwner, Name: "lib", Version: ""}

	changes, err := compare(context.Background(), client, spec, ver100, ver110)
	if err != nil {
		t.Fatal(err)
	}

	err = printJSON(out, diffAsJSON(libName, ver100, ver110, changes))
	if err != nil || !strings.Contains(out.String(), `"weaker": 1`) ||
		!strings.Contains(out.String(), `"from": "1.0.0"`) {
		t.Fatalf("%v %q", err, out.String())
	}
}

func TestJSONFlagIsAcceptedByTheFourCommands(t *testing.T) {
	t.Parallel()

	for _, name := range []string{cmdOutdated, cmdTree, cmdWhy, cmdDiff} {
		entry, _ := docFor(name)
		if !strings.Contains(entry.args, flagJSON) {
			t.Errorf("%s help does not list --json", name)
		}
	}

	for name, count := range map[string]int{cmdTree: 1, cmdWhy: 2, cmdDiff: 4, cmdOutdated: 3} {
		_, bad := badArgs(name, count)
		if bad {
			t.Errorf("%s refuses %d arguments", name, count)
		}
	}
}

//nolint:paralleltest // t.Chdir
func TestCompleteOffersCommandsFlagsAndInstalledPackages(t *testing.T) {
	updateFixture(t, 200*time.Hour, provedClaims)

	for _, sample := range []struct {
		args []string
		want []string
	}{
		{[]string{"out"}, []string{cmdOutdated}},
		{[]string{cmdOutdated, "--j"}, []string{"--json"}},
		{[]string{cmdRemove, ""}, []string{libName}},
		{[]string{cmdWhy, "github.com/acme/"}, []string{libName}},
		{[]string{cmdCompletion, "p"}, []string{"powershell"}},
		{[]string{cmdSelf, ""}, []string{cmdInstall, cmdUninstall, cmdUpdate}},
	} {
		code, out, _ := runCLI(t, append([]string{cmdComplete}, sample.args...)...)
		if code != exitOK || !slices.Equal(strings.Fields(out), sample.want) {
			t.Errorf("%v: code %d, got %q, want %v", sample.args, code, out, sample.want)
		}
	}

	_, out, _ := runCLI(t, cmdComplete, "")
	_, flags, _ := runCLI(t, cmdComplete, cmdTree, "--")

	if !strings.Contains(out, cmdSelf) || !strings.Contains(out, cmdNew) ||
		!strings.Contains(flags, flagJSON) {
		t.Errorf("commands %q, tree flags %q", out, flags)
	}
}

func TestNewWritesAProjectRtlyCanPack(t *testing.T) {
	t.Chdir(t.TempDir())

	code, out, errText := runCLI(t, cmdNew, "github.com/acme/widgets")
	if code != exitOK || !strings.Contains(out, "Created widgets") ||
		!strings.Contains(out, "Chose licence Apache-2.0 and description") {
		t.Fatalf("%d %q %q", code, out, errText)
	}

	for _, name := range projectFiles() {
		_, err := os.Stat(filepath.Join("widgets", filepath.FromSlash(name)))
		if err != nil {
			t.Errorf("missing %s: %v", name, err)
		}
	}

	packed, err := pack.Pack("widgets")
	if err != nil || packed.Name != widgets || packed.Version != "0.1.0" {
		t.Fatalf("%+v %v", packed, err)
	}
}

func TestNewWritesAgentsUnlessToldNot(t *testing.T) {
	t.Chdir(t.TempDir())

	code, _, errText := runCLI(t, cmdNew, "github.com/acme/widgets")

	body, err := os.ReadFile(filepath.Join("widgets", "AGENTS.md"))
	if code != exitOK || err != nil ||
		!strings.HasPrefix(string(body), "# github.com/acme/widgets\n") {
		t.Fatalf("%d %q %q %v", code, errText, body, err)
	}

	code, _, errText = runCLI(t, cmdNew, "github.com/acme/gadgets", flagNoAgents)

	_, err = os.Stat(filepath.Join("gadgets", "AGENTS.md"))
	if code != exitOK || !os.IsNotExist(err) {
		t.Fatalf("%d %q %v", code, errText, err)
	}
}

const (
	srcLib     = "src/lib.rt"
	ignoreFile = ".gitignore"
)

func projectFiles() []string {
	return []string{
		moduleFile, buildBazel, srcLib, "proofs/Lib.antt", ignoreFile,
		"README.md", pack.ManifestFile, bazel.IgnoreFile, versionPin,
	}
}

func TestNewRefusesATakenFolderAndABadName(t *testing.T) {
	t.Chdir(t.TempDir())

	err := os.MkdirAll("widgets", 0o750)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(filepath.Join("widgets", "keep.txt"), []byte("x"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	code, _, errText := runCLI(t, cmdNew, "github.com/acme/widgets")
	if code != exitRefused || !strings.Contains(errText, "not empty") {
		t.Fatalf("%d %q", code, errText)
	}

	code, _, errText = runCLI(t, cmdNew, "acme/libs/x")
	if code != exitUsage || !strings.Contains(errText, "gitlab.com/acme/libs/x") {
		t.Fatalf("%d %q", code, errText)
	}

	code, _, _ = runCLI(t, cmdNew, "9widgets")
	if code != exitUsage {
		t.Fatalf("code %d", code)
	}
}

func TestSelfRefusesAnythingButUpdate(t *testing.T) {
	t.Parallel()

	code, _, errText := runCLI(t, cmdSelf, "bogus")
	if code != exitUsage || !strings.Contains(errText, "rtly self update") {
		t.Fatalf("%d %q", code, errText)
	}
}

const (
	ownerName   = "acme"
	userName    = "bea"
	linkedSpace = "github.com/acme/libs"
	buildBazel  = "BUILD.bazel"
	lib100      = "github.com/acme/lib@1.0.0"
)
