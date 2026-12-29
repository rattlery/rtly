package main

import (
	"os"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
)

const (
	bom      = "\xef\xbb\xbf"
	utf16    = "\xff\xfed\x00"
	saveUTF8 = "save the file as UTF-8"
	wantsLib = "dependencies = [\"github.com/acme/lib\"]\n"
)

func TestProjectFilesWithAByteOrderMark(t *testing.T) { //nolint:paralleltest // t.Chdir
	oneHub(t)
	put(t, "rtly.toml", bom+wantsLib)
	mustRun(t, cmdLock)

	data, err := os.ReadFile(lock.FileName)
	if err != nil {
		t.Fatal(err)
	}

	put(t, lock.FileName, bom+string(data))
	put(t, pack.ManifestFile, bom+"{\"name\":\"github.com/acme/app\"}")
	mustRun(t, cmdList)

	file, err := lock.Read(".")
	if err != nil || len(file.Packages) != 1 {
		t.Fatal(file, err)
	}

	man, err := pack.ReadManifest(".")
	if err != nil || strings.HasPrefix(string(man), bom) {
		t.Fatalf("%q %v", man, err)
	}
}

func TestProjectFilesInUTF16(t *testing.T) {
	t.Chdir(t.TempDir())

	for _, name := range []string{config.FileName, lock.FileName, pack.ManifestFile} {
		put(t, name, utf16)
	}

	_, tomlErr := config.Load(".")
	_, lockErr := lock.Read(".")
	_, manErr := pack.ReadManifest(".")

	for _, err := range []error{tomlErr, lockErr, manErr} {
		if err == nil || !strings.Contains(err.Error(), saveUTF8) {
			t.Error(err)
		}
	}
}

func TestLockRebuildsAConflictedLockFile(t *testing.T) { //nolint:paralleltest // t.Chdir
	oneHub(t)
	put(t, "rtly.toml", wantsLib)
	put(t, lock.FileName, "<<<<<<< HEAD\n[[package]]\n=======\n>>>>>>> other\n")

	code, out, errText := runCLI(t, cmdLock)
	if code != exitOK || strings.Count(out+errText, "merge conflict") != 1 {
		t.Fatalf("%d %q %q", code, out, errText)
	}

	file, err := lock.Read(".")
	if err != nil || len(file.Packages) != 1 {
		t.Fatal(file, err)
	}
}

func TestShownTierIsTheOneMinTierEnforces(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := oneHub(t)
	served.Package = `{"versions":[{"version":"1.0.0","tier":"proved","via":"ci",` +
		`"recheck":{"status":"rechecked"}}]}`

	const note = "without a signature, which min_tier does not count"

	for _, args := range [][]string{{cmdInfo, libName}, {cmdAdd, libName}} {
		out := mustRun(t, args...)
		if strings.Contains(out, "Trust: re-checked") || strings.Contains(out, ": re-checked (") ||
			strings.HasSuffix(strings.SplitN(out, "\n", 2)[0], ": re-checked") ||
			!strings.Contains(out, note) {
			t.Errorf("%v: %q", args, out)
		}
	}

	served.Verdict = wordSigned

	out := mustRun(t, cmdInfo, libName)
	if !strings.Contains(out, "Trust: re-checked") || strings.Contains(out, note) {
		t.Errorf("signed: %q", out)
	}
}

func TestHelpEnvironmentListsEveryVariable(t *testing.T) {
	t.Parallel()

	_, out, _ := runCLI(t, cmdHelp, "environment")

	for _, name := range []string{
		"RTLY_HUB", "RTLY_FILES", "RTLY_CACHE", "RTLY_KEY", "RTLY_INSTALL", "RTLY_NO_MODIFY_PATH",
		"RTLY_RELEASES", "RTLY_MIRROR", "RTLY_WITNESS_KEYS", "RTLY_WITNESS_QUORUM", "RTLY_NO_UPDATE_NOTIFIER",
		"RTLY_NO_STATS", "DO_NOT_TRACK", "NO_COLOR", "TERM", "WT_SESSION", "HTTPS_PROXY", "NO_PROXY",
		"PATH", "CC", "RATTLE_HOME", "LOCALAPPDATA", "CI", "GITHUB_ACTIONS", "GITLAB_CI", "CIRCLECI",
		"BUILDKITE", "TF_BUILD", "JENKINS_URL", "GITHUB_STEP_SUMMARY",
		"ACTIONS_ID_TOKEN_REQUEST_URL", "ACTIONS_ID_TOKEN_REQUEST_TOKEN",
	} {
		if !strings.Contains(out, name) {
			t.Error("missing", name)
		}
	}
}
