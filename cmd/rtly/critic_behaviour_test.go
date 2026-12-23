package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestBareNameWithoutALockSaysThereIsNone(t *testing.T) {
	t.Chdir(t.TempDir())

	for _, args := range [][]string{{cmdList, flagJSON}, {cmdRemove, "hex"}, {cmdWhy, "hex"}} {
		code, _, errText := runCLI(t, args...)
		if code != exitUsage || !strings.Contains(errText, "no rtly.lock in ") {
			t.Errorf("%v: code %d, err %q", args, code, errText)
		}
	}
}

func TestBareNameNotInLock(t *testing.T) {
	t.Chdir(t.TempDir())

	lockText := "[[package]]\nname = \"github.com/acme/hex\"\nversion = \"1.0.0\"\n" +
		"sha256 = \"" + strings.Repeat("a", 64) + "\"\n"

	err := os.WriteFile("rtly.lock", []byte(lockText), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	for _, command := range []string{cmdWhy, cmdRemove, cmdUpdate} {
		code, _, errText := runCLI(t, command, "hexx")
		if code != exitRefused ||
			!strings.Contains(errText, "hexx is not in rtly.lock: did you mean hex?") {
			t.Errorf("%s: code %d, err %q", command, code, errText)
		}
	}

	code, _, errText := runCLI(t, cmdTree, "github.com/acme/hex")
	if code != exitUsage || !strings.Contains(errText, "tree takes no argument") {
		t.Errorf("tree: code %d, err %q", code, errText)
	}
}

func TestAddLatestMovesTheRange(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := fetchtest.NewImported(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Time{}, Claims: "", Data: fetchtest.TarManifest(t, "module m\n", "{}")},
		ver110: {Time: time.Time{}, Claims: "", Data: fetchtest.TarManifest(t, "module n\n", "{}")},
	}, "publish", `{"github":"ada"}`)
	pointAt(t, served)
	t.Chdir(t.TempDir())
	writeFile(t, "rtly.toml", "dependencies = [\"github.com/acme/lib@=1.0.0\"]\n")

	mustRun(t, cmdAdd, "github.com/acme/lib@latest")

	got, err := os.ReadFile("rtly.toml")
	if err != nil || !strings.Contains(string(got), "github.com/acme/lib@=1.1.0") {
		t.Fatal(string(got), err)
	}
}

func TestInitInAnEmptyFolderPointsToNew(t *testing.T) {
	t.Chdir(t.TempDir())

	code, out, errText := runCLI(t, cmdInit)
	if code != exitUsage || out != "" ||
		!strings.Contains(errText, "rtly new <github.com/owner/name> starts one") {
		t.Errorf("code %d, out %q, err %q", code, out, errText)
	}
}
