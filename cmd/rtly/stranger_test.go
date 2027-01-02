package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestAddToTakesOneLeadingSlashAsTwo(t *testing.T) { //nolint:paralleltest // t.Chdir
	wireHub(t)
	writeFile(t, "BUILD.bazel", "rattle_library(name = \"app\", deps = [])\n")

	has(t, mustRun(t, cmdAdd, oneName, flagTo, "/:app"), " in //:app")
}

func TestAddToWithoutAModuleChangesNothing(t *testing.T) { //nolint:paralleltest // t.Chdir
	wireHub(t)

	err := os.Remove(moduleFile)
	if err != nil {
		t.Fatal(err)
	}

	badTarget(t, "there is no MODULE.bazel here", cmdAdd, oneName, flagTo, "//:app")
}

func TestInfoNamesAnUnknownFlag(t *testing.T) {
	t.Chdir(t.TempDir())

	code, out, errText := runCLI(t, cmdInfo, "--zzzbogus")
	if code != exitUsage || !strings.Contains(errText, "unknown flag --zzzbogus") {
		t.Fatal(code, out, errText)
	}
}

func TestTreeNamesAnUnknownFlag(t *testing.T) {
	t.Chdir(t.TempDir())

	code, out, errText := runCLI(t, "tree", "--zzzbogus")
	if code != exitUsage || !strings.Contains(errText, "unknown flag --zzzbogus was ignored") {
		t.Fatal(code, out, errText)
	}
}

func TestHelpNamesTheWitnessFlag(t *testing.T) {
	t.Parallel()

	_, out, _ := runCLI(t, cmdHelp, "environment")
	said(t, out, "--witness-key <key>")
}

func TestHelpSaysExampleNamesAreStandIns(t *testing.T) {
	t.Parallel()

	_, out, _ := runCLI(t, cmdAdd, "--help")
	said(t, out, "stand-ins")

	_, out, _ = runCLI(t, "tree", "--help")
	if strings.Contains(out, "stand-ins") {
		t.Error(out)
	}
}

func TestInfoSaysADownHubOnce(t *testing.T) {
	off := newOffline(t)
	live := ownerHub(t, &off)
	t.Chdir(t.TempDir())

	files := httptest.NewServer(live.Server.Config.Handler)
	t.Cleanup(files.Close)
	t.Setenv("RTLY_FILES", files.URL)

	live.Server.Config.Handler = http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.WriteHeader(http.StatusServiceUnavailable)
	})

	code, out, errText := runCLI(t, cmdInfo, "github.com/acme/lib")
	all := out + errText

	if code != exitNetwork || strings.Count(all, "could not be looked up") != 1 ||
		strings.Count(all, "no host gave a key list") != 1 ||
		strings.Contains(out, "Note:") {
		t.Fatal(code, out, errText)
	}
}
