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

	has(t, mustRun(t, cmdAdd, oneName, flagTo, "/:app"), "in the deps of //:app")
}

func TestAddToWithoutAModuleChangesNothing(t *testing.T) { //nolint:paralleltest // t.Chdir
	wireHub(t)

	err := os.Remove(moduleFile)
	if err != nil {
		t.Fatal(err)
	}

	badTarget(t, "there is no MODULE.bazel here", cmdAdd, oneName, flagTo, "//:app")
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

	if code != exitOK || strings.Count(all, "could not") != 1 || strings.Contains(out, "Note:") {
		t.Fatal(code, out, errText)
	}
}
