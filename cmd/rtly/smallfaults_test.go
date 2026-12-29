package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/pack"
)

func TestPublishingAnUnchangedVersionSaysOnlyThat(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	off := newOffline(t)
	live := ownerHub(t, &off)
	live.KeyRequired = false
	live.Mutate = answering(func(a map[string]any) {
		a["warnings"] = []string{hubUnchanged}
	})

	t.Chdir(off.dir)

	code, out, errText := runCLI(t, cmdPublish, flagArchive, off.archive)
	if code != exitOK || !strings.Contains(out, "is already published: nothing changed.") {
		t.Fatalf("%d %q %q", code, out, errText)
	}

	for _, unwanted := range []string{"Published ", "Queued", "Checked", cmdYank, "warning:"} {
		if strings.Contains(out+errText, unwanted) {
			t.Errorf("says %q: %q %q", unwanted, out, errText)
		}
	}

	code, out, errText = runCLI(t, cmdPublish, flagArchive, off.archive, flagJSON)

	var reply map[string]any

	err := json.Unmarshal([]byte(out), &reply)
	if err != nil || code != exitOK {
		t.Fatalf("%d %q %q", code, out, errText)
	}

	for _, key := range []string{
		"name", "version", "sha256", "log_index", "url", logCheckKey, warningsKey,
	} {
		if _, found := reply[key]; !found {
			t.Errorf("no %s in %q", key, out)
		}
	}
}

func TestUnchangedPublishSaysAnUncheckedReceipt(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	off := newOffline(t)
	live := ownerHub(t, &off)
	live.KeyRequired = false
	live.Mutate = answering(func(a map[string]any) {
		a["warnings"], a["index"] = []string{hubUnchanged}, 999999
	})

	t.Chdir(off.dir)

	code, out, errText := runCLI(t, cmdPublish, flagArchive, off.archive)
	if code != exitOK || !strings.Contains(out, "Not checked yet") {
		t.Fatalf("%d %q %q", code, out, errText)
	}
}

func TestAnUnchangedPublishInCIWritesTheJobSummary(t *testing.T) {
	live := fetchtest.New(t, "acme", "lib", map[string][]byte{ver100: fetchtest.Tar(t)})
	path := filepath.Join(t.TempDir(), "summary")
	t.Setenv("GITHUB_STEP_SUMMARY", path)

	deps := env{
		stdin: nil, stdout: io.Discard, errlog: log.New(io.Discard, "", 0), progress: nil,
		client: &hub.Client{Base: live.Server.URL, HTTP: live.Server.Client()}, canPublish: false,
	}
	rel := release{
		runner:      nil,
		name:        libName,
		version:     ver100,
		signature:   "",
		folder:      "",
		confirmed:   "",
		archive:     nil,
		claims:      nil,
		hubWarnings: nil,
		signLocally: false,
		inCI:        true,
		checked:     false,
		limit:       nil,
	}
	res := hub.Published{
		Name: libName, Version: ver100, SHA256: "", URL: "", Entry: "", OtherKeys: nil,
		Warnings: []string{hubUnchanged}, Index: 0,
		LogWaiting: false, RequiredOff: false, CheckRunBy: time.Time{},
	}

	err := acceptUnchanged(t.Context(), deps, &rel, &res)
	if err != nil {
		t.Fatal(err)
	}

	written, err := os.ReadFile(path) //nolint:gosec // a temp file
	if err != nil || !strings.Contains(string(written), "is already published: nothing changed") ||
		strings.Contains(string(written), "## Published") {
		t.Fatal(err, string(written))
	}
}

func TestAddingTheProjectsOwnPackageWarns(t *testing.T) {
	live := fetchtest.New(t, "acme", "lib", map[string][]byte{ver100: fetchtest.Tar(t)})
	pointAt(t, live)
	t.Chdir(t.TempDir())
	put(t, pack.ManifestFile, manifestText(t, libName, ver100))

	want := "this project is " + libName + " itself, so it would depend on itself."
	if out := mustRun(t, cmdAdd, libName, flagDryRun); !strings.Contains(out, want) {
		t.Errorf("dry run: %q", out)
	}

	want = "this project is " + libName + " itself, so it now depends on itself."
	if out := mustRun(t, cmdAdd, libName); !strings.Contains(out, want) {
		t.Errorf("add: %q", out)
	}
}

func TestRecheckWithoutAVersionTakesTheLatest(t *testing.T) {
	served := recheckHub(t, propsOf(true, false))
	t.Chdir(t.TempDir())

	spec, err := fetch.ParseSpec(libName)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer

	err = runRecheck(
		context.Background(), &out, served.Client(), picked(reproducing("sorted"), localHash), spec,
	)
	if err != nil ||
		!strings.Contains(out.String(), "so this re-checks the latest, "+ver100+".") ||
		!strings.Contains(out.String(), libName+"@"+ver100+"\n") ||
		!strings.Contains(out.String(), "matches Rattlery's verdict") {
		t.Fatal(err, out.String())
	}
}

func TestCoverageOfOneFunctionReadsRight(t *testing.T) {
	t.Parallel()

	var proved, unread, stated infoReply

	proved.Public, proved.Covered = 1, 1
	unread.Public, unread.unlisted = 1, true
	stated.Public, stated.unlisted, stated.listedAll = 1, true, true

	for want, reply := range map[string]*infoReply{
		"1 of 1 public function has a proved contract\n":              &proved,
		"1 public function, contracts not checked yet\n":              &unread,
		"1 of 1 public function states a contract, not checked yet\n": &stated,
	} {
		var out bytes.Buffer

		printCoverage(&out, reply)

		if out.String() != want {
			t.Errorf("got %q, want %q", out.String(), want)
		}
	}
}
