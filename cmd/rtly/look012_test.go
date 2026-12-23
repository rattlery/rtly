package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const brokenPin = "not a checkpoint"

func cachedPin(t *testing.T) string {
	t.Helper()

	found, err := filepath.Glob(filepath.Join(os.Getenv("RTLY_CACHE"), "log", "*"))
	if err != nil || len(found) != 1 {
		t.Fatal(found, err)
	}

	return found[0]
}

func TestVendoredFilesInstallBesideABrokenCache(t *testing.T) { //nolint:paralleltest // t.Chdir
	oneHub(t)
	mustRun(t, cmdAdd, libName)
	mustRun(t, cmdVendor)
	freshClone(t)
	writeFile(t, cachedPin(t), brokenPin)

	code, out, errText := runCLI(t, cmdFetch, "--offline")
	if code != exitOK {
		t.Fatal(code, out, errText)
	}
}

func TestABrokenCacheCheckpointIsReplaced(t *testing.T) { //nolint:paralleltest // t.Chdir
	oneHub(t)
	mustRun(t, cmdAdd, libName)

	pin := cachedPin(t)
	writeFile(t, pin, brokenPin)

	mustRun(t, cmdVerify)

	kept, err := os.ReadFile(pin) //nolint:gosec // a test folder
	if err != nil || string(kept) == brokenPin {
		t.Fatal("the broken checkpoint stays", err)
	}
}

func TestALeftCacheLockCostsNoWait(t *testing.T) { //nolint:paralleltest // t.Chdir
	twoPackages(t)
	mustRun(t, cmdAdd, libName, leafName)

	pin := cachedPin(t)
	writeFile(t, pin+".lock", "")

	err := os.Remove(pin)
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()

	mustRun(t, cmdVerify)

	if took := time.Since(start); took > time.Second {
		t.Errorf("verify took %s", took)
	}
}

func TestANewProjectNeedsNoProofAgainstTheCache(t *testing.T) {
	served := oneHub(t)
	mustRun(t, cmdAdd, libName)
	served.Grow(t)

	var asked atomic.Int64

	inner := served.Server.Config.Handler
	served.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/v0/log/consistency" ||
				strings.HasPrefix(req.URL.Path, "/log/tile") {
				asked.Add(1)
				resp.WriteHeader(http.StatusServiceUnavailable)

				return
			}

			inner.ServeHTTP(resp, req)
		},
	)

	t.Chdir(t.TempDir())

	mustRun(t, cmdAdd, libName)

	if asked.Load() > 2 {
		t.Fatalf("asked %d times for a proof the hub cannot give", asked.Load())
	}
}

func TestUpdateNamesAnOverrideItLeaves(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, leafName+"@"+ver100)
	writeFile(t, "rtly.toml", "dependencies = [\"github.com/acme/leaf\"]\n")
	writeFile(t, "MODULE.bazel", readText(t, "MODULE.bazel")+
		"single_version_override(module_name = \"rtly_github.com_acme_leaf\", version = \"1.1.0\")\n")

	has(t, mustRun(t, cmdUpdate, leafName), "Warning: MODULE.bazel has a "+
		"single_version_override of rtly_github.com_acme_leaf, so Bazel may build something else than 2.0.0")
}

func TestCommandsWithoutAProjectExitZeroAsIn0110(t *testing.T) {
	t.Chdir(t.TempDir())

	for _, name := range []string{cmdList, cmdTree, cmdLicenses, cmdUpdate, cmdVendor} {
		code, out, errText := runCLI(t, name)
		if code != exitOK || out != "" || strings.Count(errText, "\n") != 1 ||
			!strings.HasPrefix(errText, "Warning: no rtly packages in ") ||
			!strings.HasSuffix(errText, ": "+noLockHint+".\n") {
			t.Errorf("%s: %d %q %q", name, code, out, errText)
		}
	}

	writeFile(t, "rtly.toml", "dependencies = [\"github.com/acme/hex\"]\n")

	code, _, errText := runCLI(t, cmdList)
	if code != exitOK || !strings.HasSuffix(errText, ": run rtly lock.\n") {
		t.Errorf("list with rtly.toml: %d %q", code, errText)
	}
}

func TestUpdateWithoutALockKeepsItsKeys(t *testing.T) {
	t.Chdir(t.TempDir())

	out := mustRun(t, cmdUpdate, flagJSON)
	has(t, out, `"updated": []`)
	has(t, out, `"held_back": []`)
}

func TestAddAgainKeepsALineWithoutARange(t *testing.T) { //nolint:paralleltest // t.Chdir
	oneHub(t)
	mustRun(t, cmdAdd, libName)
	writeFile(t, "rtly.toml", "dependencies = [\"github.com/acme/lib\"]\n")
	mustRun(t, cmdAdd, libName)

	text, err := os.ReadFile("rtly.toml")
	if err != nil {
		t.Fatal(err)
	}

	has(t, string(text), "\"github.com/acme/lib\"")
}
