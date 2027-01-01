package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestClaimsSaysFirstThatItBuilds(t *testing.T) {
	dryProject(t)
	t.Setenv("HOME", t.TempDir())

	for name, text := range newFiles("widgets") {
		put(t, name, text)
	}

	var buf bytes.Buffer

	deps := testEnv(&buf)
	deps.stdout, deps.canPublish = &buf, true

	_ = claimsCmd(t.Context(), deps, nil) //nolint:errcheck // there is no toolchain here

	if !strings.HasPrefix(buf.String(), "Building and proving without your bazelrc files") {
		t.Error(buf.String())
	}

	_, out, _ := runCLI(t, cmdClaims, "--help")
	said(t, out, "take minutes")
}

func TestPublishAllDryRunShowsEachPackage(t *testing.T) { //nolint:paralleltest // t.Chdir
	allRepo(t, &allHub{
		sent: 0, refused: 0, unlogged: 0, down: "", released: nil,
		status: 0, lists: "",
	})

	code, out := publishHere(t, flagAll, flagDryRun)
	if code != exitOK || strings.Count(out, "bytes before compression") != 3 ||
		strings.Count(out, "Claims: ") != 3 {
		t.Fatal(code, out)
	}

	said(t, out, "github.com/acme/zbase 1.0.0 (", "README.md", "Publish order:")

	_, out, _ = runCLI(t, cmdPublish, flagDryRun)
	said(t, out, "rtly publish --all --dry-run")

	if strings.Contains(out, "README.md") {
		t.Error(out)
	}
}

func TestBumpWarnsFirstAndTagsOnlyInARepository(t *testing.T) { //nolint:paralleltest // t.Chdir
	bumpFolder(t)

	var buf bytes.Buffer

	deps := testEnv(&buf)
	deps.stdout = &buf

	err := bumpCmd(t.Context(), deps, []string{"0.0.2"})
	if err != nil || !strings.HasPrefix(buf.String(), "Warning: 0.0.2 is not newer than 1.0.0.") ||
		strings.Contains(buf.String(), "git tag") {
		t.Fatal(err, buf.String())
	}
}

func TestNewNamesBumpAndTheDryRun(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())

	var buf bytes.Buffer

	deps := testEnv(&buf)
	deps.stdout, deps.canPublish = &buf, false

	err := newCmd(t.Context(), deps, []string{acmeWidgets})
	if err != nil {
		t.Fatal(err)
	}

	said(t, buf.String(), "rtly publish --dry-run", "rtly bump")
	said(t, contents(t, filepath.Join("widgets", "AGENTS.md")),
		"rtly bump patch", "rtly publish --dry-run")
}

func TestOfflineVerifySaysWhatPassedAndWhatItLeftOut(t *testing.T) {
	served := signedHub(t, fetchtest.Tar(t))
	runHub(t, served)
	mustRun(t, cmdAdd, "github.com/acme/app")
	fetchtest.Down(served.Server)
	t.Setenv(agent.OfflineEnv, "1")
	t.Setenv("RTLY_CACHE", t.TempDir())

	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	stderr := os.Stderr
	os.Stderr = write

	code, out, errOut := runCLI(t, cmdVerify)
	os.Stderr = stderr
	closed := write.Close()
	warned, err := io.ReadAll(read)

	if closed != nil || err != nil {
		t.Fatal(closed, err)
	}

	if code != exitNetwork || strings.Count(errOut+string(warned), "offline,") != 1 {
		t.Fatal(code, errOut, string(warned))
	}

	said(t, out, "The files match rtly.lock for 1 package,", "not a full verify")
}
