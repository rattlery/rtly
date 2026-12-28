package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/say"
)

const (
	newestHash  = "sha256:f33002fbf311d44a0c1d4df229dbcbed5bdb06e401a992fb12f615fdc35747e0"
	anyName     = "github.com/acme/anywhere"
	anyVersion  = "0.0.7"
	newestReply = `{"latest":"0.1.1","versions":[{"version":"0.1.1",` +
		`"claims":{"compiler_hash":"` + newestHash + `"}}]}`
)

func releasesAt(t *testing.T) {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		http.Redirect(resp, req, "/tag/v9.9.9", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("RTLY_RELEASES", srv.URL)
}

func toolchainHub(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("PATH", "")
	releasesAt(t)
	put(t, "README.md", "# A library\n")
	put(t, ".git/config", "[remote \"origin\"]\n\turl = https://github.com/acme/anywhere.git\n")

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		say.Printf(resp, "%s", newestReply)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("RTLY_HUB", srv.URL)
}

func TestInitTakesTheNewestToolchainFromTheHub(t *testing.T) { //nolint:paralleltest // t.Chdir
	toolchainHub(t)

	code, out, errOut := runCLI(t, cmdInit, flagCI, "--name", anyName,
		"--description", "A library.", "--license", "MIT")
	if code != exitOK || !strings.Contains(out, "github.com/rattlery/rattle-toolchain 0.1.1") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}

	written, err := os.ReadFile("rattlery.json")
	if err != nil || !strings.Contains(string(written), newestHash) {
		t.Fatalf("%v: %s", err, written)
	}
}

func TestInitCIWritesTheWorkflowWithoutAHub(t *testing.T) {
	toolchainHub(t)
	t.Setenv("RTLY_HUB", deadAddress)

	code, out, errOut := runCLI(t, cmdInit, flagCI, "--name", anyName,
		"--description", "A library.", "--license", "MIT")
	if code != exitOK || !strings.Contains(out+errOut, "rattlery.json was not written") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}

	_, err := os.Stat(".github/workflows")
	if err != nil {
		t.Fatal(err)
	}
}

func TestInitCIWarnsOfABadLicenceWithoutAHub(t *testing.T) {
	toolchainHub(t)
	t.Setenv("RTLY_HUB", deadAddress)

	code, out, errOut := runCLI(t, cmdInit, flagCI, "--name", anyName,
		"--description", "A library.", "--license", "NOPE")
	if code != exitOK || !strings.Contains(out+errOut, "--license is not valid") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
}

func TestASecondInitCIFinishesWhatTheHubCutShort(t *testing.T) {
	toolchainHub(t)

	live := os.Getenv("RTLY_HUB")
	args := []string{
		cmdInit,
		flagCI,
		flagName,
		anyName,
		flagDescription,
		aLibrary,
		flagLicense,
		aLicense,
	}

	t.Setenv("RTLY_HUB", deadAddress)

	code, out, errOut := runCLI(t, args...)
	if code != exitOK || !strings.Contains(out+errOut, "it lacks the compiler hash") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}

	t.Setenv("RTLY_HUB", live)
	mustRun(t, args...)

	written, err := os.ReadFile("rattlery.json")
	if err != nil || !strings.Contains(string(written), newestHash) {
		t.Fatalf("%v: %s", err, written)
	}
}

func TestBareCacheAndSelfUpdateCheck(t *testing.T) { //nolint:paralleltest // t.Setenv
	releasesAt(t)

	code, out, errOut := runCLI(t, cmdCache)
	if code != exitOK {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}

	for _, args := range [][]string{{cmdSelf, cmdUpdate, flagCheck}, {"self-update", flagCheck}} {
		code, out, errOut = runCLI(t, args...)
		if code != exitOK || !strings.Contains(out, "9.9.9") {
			t.Fatalf("%v: code %d, out %q, err %q", args, code, out, errOut)
		}
	}
}

func TestInfoListsFunctionsWithContracts(t *testing.T) {
	t.Parallel()

	claims := `{"properties":[` +
		`{"covers":"a::read","status":"proved","statement":"fn read() ensures { true }"},` +
		`{"covers":"a::read","status":"assumed","statement":""},` +
		`{"covers":"a::plain","status":"proved","statement":"fn plain()"}]}`
	hub := fetchtest.NewWith(t, "acme", "anywhere", map[string]fetchtest.Release{
		anyVersion: {Claims: claims, Data: []byte("x"), Time: time.Time{}},
	})

	got, unlisted := functions(context.Background(), hub.Client(), &fetch.Result{
		Name: anyName, Version: anyVersion, SHA256: "", Publisher: "", Index: 0, Direct: true,
		Tier: "", Imported: false, TrustTier: "",
	})
	if unlisted || len(got) != 1 || got[0] != (infoFunction{Name: "a::read", Proved: 1, Total: 2}) {
		t.Fatalf("%+v", got)
	}

	if from := importedFrom(anyName, ""); from != "imported from "+anyName {
		t.Fatal(from)
	}
}
