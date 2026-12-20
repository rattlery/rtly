package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
