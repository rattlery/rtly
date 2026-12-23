package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKeyAddAsksBeforeRegistering(t *testing.T) {
	t.Setenv("RTLY_KEY", filepath.Join(t.TempDir(), "owner.key"))
	t.Setenv("GITLAB_CI", "")
	t.Setenv("GITHUB_ACTIONS", "")

	code, _, _ := runCLI(t, cmdKey, "new")
	if code != exitOK {
		t.Fatalf("exit %d", code)
	}

	code, out, errOut := runCLI(t, cmdKey, "add", keyOwner)
	if code != exitUsage || !strings.Contains(out, "Publishing from CI without the key stops") ||
		!strings.Contains(errOut, "nothing was registered") {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
}

func TestKeyNewWritesAKeyOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "owner.key")
	t.Setenv("RTLY_KEY", path)

	code, out, _ := runCLI(t, cmdKey, "new")
	if code != exitOK || !strings.Contains(out, "key id ") {
		t.Fatalf("exit %d: %s", code, out)
	}

	_, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	code, _, _ = runCLI(t, cmdKey, "new")
	if code != exitRefused {
		t.Fatalf("a second key was made, exit %d", code)
	}

	code, _, _ = runCLI(t, cmdKey, "bogus")
	if code != exitUsage {
		t.Fatalf("exit %d", code)
	}
}
