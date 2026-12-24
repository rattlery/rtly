package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

func bazelHome(t *testing.T) string {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())

	old := bazel.AccountHome
	bazel.AccountHome = func() (string, error) { return home, nil }

	t.Cleanup(func() { bazel.AccountHome = old })

	return filepath.Join(home, ".cache", "rtly", "bazel-disk")
}

func TestLockedFetchKeepsBazelrc(t *testing.T) {
	bazelHome(t)
	t.Chdir(t.TempDir())
	put(t, "MODULE.bazel", appModule)
	put(t, ".bazelrc", "build --jobs=4\n")

	out := new(bytes.Buffer)
	keepBazelOut(testEnv(out), []string{cmdFetch, flagLocked})

	got := readText(t, ".bazelrc")
	if got != "build --jobs=4\n" || strings.Contains(out.String(), "bazelrc") {
		t.Fatalf("%q %q", got, out)
	}

	put(t, ".bazelrc", "try-import %workspace%/.rtly/bazelrc\n")
	out.Reset()
	keepBazelOut(testEnv(out), []string{cmdFetch, flagLocked})

	if !strings.Contains(out.String(), "~/.cache/rtly/bazel-disk") ||
		!strings.Contains(out.String(), "20 GB") {
		t.Fatalf("%q", out)
	}

	got = readText(t, filepath.Join(".rtly", ".gitignore"))
	if got != "*\n" {
		t.Fatalf("%q", got)
	}

	out.Reset()
	keepBazelOut(testEnv(out), []string{cmdFetch})

	if strings.Contains(out.String(), "bazel-disk") {
		t.Fatalf("said twice: %q", out)
	}
}

func TestHelpFetchNamesBazelrc(t *testing.T) {
	t.Parallel()

	for _, name := range []string{cmdFetch, cmdAdd} {
		code, out, errText := runCLI(t, cmdHelp, name)
		if code != exitOK || !strings.Contains(out, ".bazelrc") ||
			!strings.Contains(out, "bazel-disk") {
			t.Fatal(name, code, out, errText)
		}
	}
}

func TestCacheCleanAndUninstallCoverTheBazelCache(t *testing.T) {
	dir := bazelHome(t)
	t.Setenv("RTLY_CACHE", t.TempDir())

	blob := filepath.Join(dir, "cas", "aa", "blob")
	put(t, blob, "x")

	code, out, errText := runCLI(t, cmdCache)
	if code != exitOK || !strings.Contains(out, dir+"\n1 file,") {
		t.Fatal(code, out, errText)
	}

	plan, err := planRemoval(filepath.Join(t.TempDir(), "rtly"))
	if err != nil || !slices.Contains(plan.targets(), dir) {
		t.Fatal(plan.targets(), err)
	}

	code, out, errText = runCLI(t, cmdCache, cacheClean)

	_, statErr := os.Stat(blob)
	if code != exitOK || !strings.Contains(out, "from "+dir) || !os.IsNotExist(statErr) {
		t.Fatal(code, out, errText, statErr)
	}
}
