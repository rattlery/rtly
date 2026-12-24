package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const noOverrides = "No overrides.\n"

func TestOverrideBuildsFromAFolderAndTakesItBack(t *testing.T) {
	const (
		pkg      = "github.com/acme/widgets"
		module   = "rtly_github.com_acme_widgets"
		bazelRC  = ".bazel" + "rc"
		registry = "common --registry=https://rattlery.dev/bcr\n"
	)

	folder := t.TempDir()
	project := t.TempDir()

	t.Chdir(project)

	for name, text := range map[string]string{
		filepath.Join(folder, moduleFile):    "module(name = \"widgets\", version = \"2.0.0\")\n",
		filepath.Join(folder, "BUILD.bazel"): "",
		moduleFile:                           "module(name = \"app\")\n",
		bazelRC:                              registry,
	} {
		err := os.WriteFile(name, []byte(text), newFilePerm)
		if err != nil {
			t.Fatal(err)
		}
	}

	out := mustRun(t, cmdOverride, pkg, folder)
	if !strings.Contains(out, pkg+" now builds from "+folder) {
		t.Fatal(out)
	}

	wrapped := read(t, filepath.Join(".rtly", "override", module, moduleFile))
	if wrapped != "module(name = \""+module+"\", version = \"2.0.0\", repo_name = \"widgets\")\n" {
		t.Fatal(wrapped)
	}

	if got := read(t, bazelRC); got != registry+"try-import %workspace%/.rtly/override.bazelrc\n" {
		t.Fatal(got)
	}

	if out = mustRun(t, cmdOverride, flagJSON); !strings.Contains(out, `"name": "`+pkg+`"`) {
		t.Fatal(out)
	}

	saysNotUsed(t, pkg)

	mustRun(t, cmdOverride, flagRemove, pkg)

	if got := read(t, bazelRC); got != registry {
		t.Fatalf("%q", got)
	}

	if out = mustRun(t, cmdOverride); out != noOverrides {
		t.Fatal(out)
	}
}

func saysNotUsed(t *testing.T, pkg string) {
	t.Helper()

	for _, args := range [][]string{
		{cmdLock, flagCheck},
		{cmdRemove, "github.com/acme/other"},
	} {
		_, _, errText := runCLI(t, args...)
		if !strings.Contains(errText, "takes "+pkg+" from a local folder") {
			t.Fatal(args, errText)
		}
	}
}

func TestOverrideWantsAFullName(t *testing.T) {
	t.Chdir(t.TempDir())

	code, _, errText := runCLI(t, cmdOverride, "widgets", ".")
	if code != exitUsage {
		t.Fatal(code, errText)
	}
}

func TestOverrideBeforeAddFollowsTheLockedName(t *testing.T) { //nolint:paralleltest // t.Chdir
	const pkg = "github.com/acme/widgets"

	folder := t.TempDir()
	served := fetchtest.New(t, "acme", "other", map[string][]byte{ver100: fetchtest.Tar(t)})
	served.AddMoved(t, "acme/widgets", map[string][]byte{ver100: fetchtest.Tar(t)})
	runHub(t, served)
	writeFile(t, moduleFile, appModule)

	mustRun(t, cmdOverride, pkg, folder)
	mustRun(t, cmdAdd, pkg)

	got := read(t, filepath.Join(".rtly", "override.bazelrc"))
	if !strings.Contains(got, "--override_module=rtly_acme_widgets=") ||
		!strings.Contains(read(t, moduleFile), "\"rtly_acme_widgets\"") {
		t.Fatal(got, read(t, moduleFile))
	}

	wrapped := read(t, filepath.Join(".rtly", "override", "rtly_acme_widgets", moduleFile))
	if !strings.Contains(wrapped, "module(name = \"rtly_acme_widgets\", version = \""+ver100+"\"") {
		t.Fatal(wrapped)
	}

	_, err := os.Stat(filepath.Join(".rtly", "override", "rtly_github.com_acme_widgets"))
	if !os.IsNotExist(err) {
		t.Fatal("the old folder stays", err)
	}
}

func TestVerifySaysAnOverrideIsOn(t *testing.T) { //nolint:paralleltest // t.Chdir
	const pkg = "github.com/acme/leaf"

	folder := t.TempDir()
	leafHub(t)
	mustRun(t, cmdAdd, pkg+"@"+ver100)
	mustRun(t, cmdOverride, pkg, folder)

	for _, args := range [][]string{{cmdVerify}, {cmdAudit}} {
		_, _, errText := runCLI(t, args...)
		if !strings.Contains(errText, "takes "+pkg+" from a local folder") {
			t.Fatal(args, errText)
		}
	}

	out := mustRun(t, cmdVerify, flagJSON)
	if !strings.Contains(out, "warnings") || !strings.Contains(out, "from a local folder") {
		t.Fatal(out)
	}
}

func TestOverrideEdges(t *testing.T) {
	const (
		pkg     = "github.com/acme/widgets"
		bazelRC = ".bazel" + "rc"
		comment = "# try-import %workspace%/.rtly/override.bazelrc\n"
	)

	folder := t.TempDir()
	writeFile(t, filepath.Join(folder, "bazel-defs.bzl"), "")

	err := os.Symlink(t.TempDir(), filepath.Join(folder, "bazel-out"))
	if err != nil {
		t.Fatal(err)
	}

	t.Chdir(t.TempDir())
	writeFile(t, moduleFile, appModule)
	writeFile(t, bazelRC, comment)
	mustRun(t, cmdOverride, pkg, folder)

	if got := read(t, bazelRC); got != comment+strings.TrimPrefix(comment, "# ") {
		t.Fatalf("%q", got)
	}

	wrapper := filepath.Join(".rtly", "override", "rtly_github.com_acme_widgets")
	read(t, filepath.Join(wrapper, "bazel-defs.bzl"))

	_, err = os.Lstat(filepath.Join(wrapper, "bazel-out"))
	if !os.IsNotExist(err) {
		t.Fatal(err)
	}

	err = os.RemoveAll(folder)
	if err != nil {
		t.Fatal(err)
	}

	if out := mustRun(t, cmdOverride); !strings.Contains(out, folder+" (missing)") {
		t.Fatal(out)
	}

	mustRun(t, cmdOverride, pkg, flagRemove)
}

func TestOverrideWarnsAndKeepsOutOfOtherFolders(t *testing.T) {
	const pkg = "github.com/acme/widgets"

	t.Chdir(t.TempDir())
	writeFile(t, "rtly.lock", "<<<<<<< ours\n")

	out := mustRun(t, cmdOverride, pkg, ".")
	if !strings.Contains(out, "the module name is a guess") ||
		!strings.Contains(out, "holds this project") {
		t.Fatal(out)
	}

	_, err := os.Stat(".bazelignore")
	if !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestOverrideLeavesNothingBehindAnOutsideBazelrc(t *testing.T) {
	folder := t.TempDir()
	outside := filepath.Join(t.TempDir(), "rc")

	t.Chdir(t.TempDir())
	writeFile(t, moduleFile, appModule)
	writeFile(t, outside, "")

	err := os.Symlink(outside, ".bazel"+"rc")
	if err != nil {
		t.Fatal(err)
	}

	if code, out, _ := runCLI(t, cmdOverride, "github.com/acme/widgets", folder); code == exitOK {
		t.Fatal(out)
	}

	if out := mustRun(t, cmdOverride); out != noOverrides {
		t.Fatal(out)
	}
}
