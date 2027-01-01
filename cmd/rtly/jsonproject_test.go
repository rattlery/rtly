package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/config"
)

func oneObject(t *testing.T, args ...string) map[string]any {
	t.Helper()

	code, out, errText := runCLI(t, args...)
	if code != exitOK {
		t.Fatal(args, code, out, errText)
	}

	var reply map[string]any

	err := json.Unmarshal([]byte(out), &reply)
	if err != nil {
		t.Fatal(args, err, out)
	}

	return reply
}

const patchVer = "0.1.1"

func TestProjectCommandsReplyInJSON(t *testing.T) {
	// A remembered login is keyed by the hub, so no real one is found or revoked.
	t.Setenv("RTLY_HUB", deadAddress)
	t.Chdir(t.TempDir())

	made := oneObject(t, cmdNew, appDir, flagJSON)
	if made["folder"] != appDir || !strings.Contains(fmt.Sprint(made), "kind:project") {
		t.Error(made)
	}

	t.Chdir(appDir)

	pinned := oneObject(t, cmdToolchain, wordPin, patchVer, flagJSON)
	if pinned["toolchain"] != patchVer || pinned["file"] != config.FileName {
		t.Error(pinned)
	}

	writeFile(t, "rtly.lock", "")

	vendored := oneObject(t, cmdVendor, flagJSON)
	if vendored["vendored"] != float64(0) {
		t.Error(vendored)
	}

	agents := oneObject(t, cmdInit, flagAgents, flagJSON)
	if written, ok := agents["written"].(bool); !ok || written {
		t.Error(agents)
	}

	out := oneObject(t, cmdLogout, flagJSON)
	if loggedOut, ok := out["logged_out"].(bool); !ok || loggedOut {
		t.Error(out)
	}
}
