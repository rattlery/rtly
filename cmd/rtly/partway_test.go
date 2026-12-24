package main

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestAnUpdateStoppedPartwaySaysHowFarItGot(t *testing.T) { //nolint:paralleltest // t.Chdir
	const last = "github.com/acme/zed"

	served := settleHub(t)
	next := fetchtest.TarManifest(t, "module z\n", "{}")
	missing := fmt.Sprintf("%x", sha256.Sum256(next))
	served.AddReleases(t, last, releasesOf(map[string][]byte{
		ver100: fetchtest.TarManifest(t, "module y\n", "{}"), ver110: next,
	}))
	mustRun(t, cmdAdd, leafName+"@"+ver100, last+"@"+ver100)

	whole := served.Server.Config.Handler
	served.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if strings.Contains(req.URL.Path, missing) {
				http.NotFound(resp, req)

				return
			}

			whole.ServeHTTP(resp, req)
		})

	code, _, errText := runCLI(t, cmdUpdate, flagLatest)
	if code == exitOK {
		t.Fatal("the update did not fail")
	}

	has(t, errText, "stopped at "+last+" after updating 1 package: ")
	leafIs(t, ver200)

	if got := lockedAt(t, last); got != ver100 {
		t.Errorf("%s is %q", last, got)
	}

	_, _, errText = runCLI(t, cmdUpdate, flagLatest)
	lacks(t, errText, "stopped at")
}

func TestAChangeThatFailsChangesNothing(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, leafName, majorName)

	before := projectState(t)

	err := os.Chmod("MODULE.bazel", 0o400)
	if err != nil || os.Getuid() == 0 {
		t.Skip("root writes everything:", err)
	}

	for _, args := range [][]string{{cmdRemove, leafName, majorName}, {cmdAdd, libName}} {
		code, out, errText := runCLI(t, args...)
		if code == exitOK || strings.Contains(out, "Added") ||
			!strings.Contains(errText, "MODULE.bazel") {
			t.Fatalf("%v: code %d, out %q, err %q", args, code, out, errText)
		}

		if after := projectState(t); after != before {
			t.Errorf("%v changed %s to %s", args, before, after)
		}
	}
}

func TestPublishSaysWhatAnEmptyConfirmMeans(t *testing.T) {
	dryProject(t)
	t.Setenv("HOME", t.TempDir())
	put(t, "rattlery.json", manifestText(t, anyName, anyVersion))

	_, out, errText := runCLI(t, cmdPublish, flagConfirm, "")
	has(t, out+errText, "--confirm is empty, so the name and version are not compared")

	_, out, errText = runCLI(t, cmdPublish)
	lacks(t, out+errText, "--confirm is empty")
}

func TestDryRunNamesTheWayToPublishAGitLabName(t *testing.T) {
	dryProject(t)
	put(t, "rattlery.json", manifestText(t, "gitlab.com/acme/libs/tool", anyVersion))

	const said = "only from a GitLab CI job of its own project"

	t.Setenv("GITLAB_CI", "")

	_, out, _ := runCLI(t, cmdPublish, flagDryRun)
	has(t, out, said)
	t.Setenv("GITLAB_CI", "true")

	_, out, _ = runCLI(t, cmdPublish, flagDryRun)
	lacks(t, out, said)
}
