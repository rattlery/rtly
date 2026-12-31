package lsp_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

const (
	builderOther = "tools/bazel"
	rattleLink   = ".rtly/rattle"
)

func putIn(t *testing.T, dir, name, text string) {
	t.Helper()

	path := filepath.Join(dir, filepath.FromSlash(name))
	must(t, os.MkdirAll(filepath.Dir(path), 0o750))
	put(t, path, text)
}

func linkAs(t *testing.T, target, dir, name string) {
	t.Helper()

	path := filepath.Join(dir, filepath.FromSlash(name))
	must(t, os.MkdirAll(filepath.Dir(path), 0o750))
	_ = os.Remove(path) //nolint:errcheck // usually not there

	err := os.Symlink(target, path)
	if err != nil && runtime.GOOS == onWindows {
		t.Skip("no right to make links")
	}

	must(t, err)
}

func appModule() string {
	return "bazel_dep(name = \"" + bazel.ModuleName(libFull) + "\", version = \"" + libVersion +
		"\")\nbazel_dep(name = \"rattle\")\n" +
		"local_path_override(module_name = \"rattle\", path = \"" + rattleLink + "\")\n"
}

func TestAWarningNamesWhatSwapsTheBuilder(t *testing.T) {
	t.Parallel()

	for file, text := range map[string]string{
		builderOther:                  "#!/bin/sh\n",
		".bazeliskrc":                 "BAZELISK_BASE_URL=https://h.example\n",
		".bazelversion":               "someone/8.0.0\n",
		rattleLink + "/" + moduleName: "module(name = \"rattle\")\n",
	} {
		t.Run(file, func(t *testing.T) {
			t.Parallel()

			hub := listedHub(t)
			dir := hub.project(t)
			putIn(t, dir, moduleName, appModule())
			putIn(t, dir, file, text)

			named := strings.TrimSuffix(file, "/"+moduleName)
			session := openBoth(t, hub, dir)

			code := session.rtHover(t)
			for _, got := range []string{code, session.tomlHover(t)} {
				if !says(proofIn(t, got)) || !strings.Contains(got, "may use other code") ||
					!strings.Contains(got, named) {
					t.Errorf("%q", got)
				}
			}

			if strings.Contains(code, "),`") {
				t.Errorf("the bracket is inside the code span: %q", code)
			}
		})
	}
}

func TestNoWarningForTheToolchainLink(t *testing.T) {
	t.Parallel()

	home, err := os.UserHomeDir()
	must(t, err)

	hub := listedHub(t)
	dir := hub.project(t)
	putIn(t, dir, moduleName, appModule())
	putIn(t, dir, ".bazelversion", "8.2.1\n")
	linkAs(t, filepath.Join(home, ".rattle", "workspaces", "none", "rattle"), dir, rattleLink)

	session := openBoth(t, hub, dir)
	for _, got := range []string{session.rtHover(t), session.tomlHover(t)} {
		if !says(proofIn(t, got)) || strings.Contains(got, "may use other code") {
			t.Errorf("%q", got)
		}
	}
}

func TestALinkOutOfTheProjectIsNotRead(t *testing.T) {
	t.Parallel()

	for _, name := range []string{
		".rtly/checkpoint", ".rtly/witnessed", ".rtly/exec/" + strings.Repeat("a", 64),
		"vendor/rtly/checkpoint", "vendor/rtly/" + strings.Repeat("b", 64),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			hub := listedHub(t)
			dir := hub.project(t)
			outside := filepath.Join(t.TempDir(), "secret")
			put(t, outside, "OUTSIDE FILE\n")
			linkAs(t, outside, dir, name)

			lines := openBoth(t, hub, dir).hover(t)
			neverSaysProved(t, lines)

			if !strings.Contains(lines[0], "rtly does not follow") {
				t.Errorf("%q", lines[0])
			}
		})
	}
}
