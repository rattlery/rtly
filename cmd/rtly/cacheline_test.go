package main

import (
	"path/filepath"
	"strings"
	"testing"
)

const cacheRC = "try-import %workspace%/.rtly/bazelrc\nbuild --jobs=4\n"

func TestBumpTidyAndOverrideKeepTheCacheLine(t *testing.T) { //nolint:paralleltest // t.Chdir
	bazelHome(t)

	folder := t.TempDir()
	wireHub(t)
	writeFile(t, "rattlery.json", `{"name":"github.com/acme/mine","version":"1.0.0"}`)
	writeFile(t, ".bazelrc", cacheRC)
	mustRun(t, cmdAdd, oneName)

	has(t, read(t, ".bazelrc"), cacheRC)

	mustRun(t, cmdBump, "patch", flagOffline)
	mustRun(t, cmdTidy, flagFix, flagOffline)
	has(t, read(t, ".bazelrc"), cacheRC)

	tidied := read(t, ".bazelrc")

	mustRun(t, cmdOverride, oneName, folder)
	has(t, read(t, ".bazelrc"), tidied)
	mustRun(t, cmdOverride, flagRemove, oneName)

	if got := read(t, ".bazelrc"); got != tidied {
		t.Fatalf("override: %q", got)
	}
}

func TestPublishAllKeepsTheCacheLine(t *testing.T) { //nolint:paralleltest // t.Chdir
	bazelHome(t)

	fake := &allHub{sent: 0, refused: 0, unlogged: 0, released: nil, down: "", status: 0, lists: ""}
	allRepo(t, fake)

	for _, name := range []string{appDir, loneDir, base} {
		put(t, filepath.Join(name, ".bazelrc"), cacheRC)
	}

	for _, flag := range []string{flagDryRun, flagYes} {
		code, out := publishHere(t, flagAll, flag)
		if code != exitOK {
			t.Fatal(code, out)
		}

		for _, name := range []string{appDir, loneDir, base} {
			if got := readText(t, filepath.Join(name, ".bazelrc")); got != cacheRC {
				t.Fatalf("%s %s: %q", flag, name, got)
			}
		}
	}
}

func TestLockOfACloneWritesTheCacheLine(t *testing.T) { //nolint:paralleltest // t.Chdir
	bazelHome(t)
	wireHub(t)
	writeFile(t, "rtly.toml", "dependencies = [\""+oneName+"\"]\n")

	const own = "build --jobs=4\n# mine\n"

	writeFile(t, ".bazelrc", own)
	mustRun(t, cmdLock)

	got := read(t, ".bazelrc")
	if !strings.HasPrefix(got, "try-import %workspace%/.rtly/bazelrc\n"+own) {
		t.Fatalf("%q", got)
	}
}
