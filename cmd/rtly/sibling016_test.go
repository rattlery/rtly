package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newSiblings(t *testing.T) string {
	t.Helper()

	siblingHub(t, nil)

	own := "module(name = \"app\")\n"
	put(t, filepath.Join(appDir, moduleFile), own)
	put(
		t,
		filepath.Join(appDir, "BUILD.bazel"),
		"filegroup(name = \"g\", srcs = [\"@zbase//:f\"])\n",
	)

	return own
}

func TestOverrideTakesAnUnpublishedSiblingIntoModule(t *testing.T) {
	own := newSiblings(t)

	t.Chdir(appDir)

	out := mustRun(t, cmdOverride, siblingName, filepath.Join("..", base))
	if strings.Contains(out, "rtly add") {
		t.Fatal(out)
	}

	got := read(t, moduleFile)
	if !strings.Contains(got, "bazel_dep(name = \"zbase\"") ||
		!strings.Contains(
			got,
			"local_path_override(module_name = \"zbase\", path = \"../zbase\")",
		) {
		t.Fatal(got)
	}

	if out = mustRun(t, cmdOverride); !strings.Contains(out, siblingName) {
		t.Fatal(out)
	}

	t.Chdir("..")

	_, out = publishHere(t, flagAll, flagDryRun)
	said(t, out, "2. "+allApp+" 1.0.0 (app), needs "+siblingName)

	if strings.Contains(out, "rtly add") {
		t.Fatal(out)
	}

	t.Chdir(appDir)
	mustRun(t, cmdOverride, flagRemove, siblingName)

	if got = read(t, moduleFile); got != own {
		t.Fatalf("%q", got)
	}
}

func TestOverrideTakesAFolderWithBracketsAndAnApostrophe(t *testing.T) {
	own := newSiblings(t)
	t.Chdir(appDir)

	folder := filepath.Join("..", "ann's copy (2)")

	err := os.CopyFS(folder, os.DirFS(filepath.Join("..", base)))
	if err != nil {
		t.Fatal(err)
	}

	for range 2 {
		mustRun(t, cmdOverride, siblingName, folder)
		said(t, mustRun(t, cmdOverride), siblingName, "ann's copy (2)")
	}

	mustRun(t, cmdOverride, flagRemove, siblingName)

	if got := read(t, moduleFile); got != own {
		t.Fatalf("%q", got)
	}

	put(t, moduleFile, own+"local_path_override(path = \"../a (2)\", module_name = \"zbase\")\n")
	said(t, refusedOverride(t, siblingName, folder), "already has a local_path_override of zbase")
}

func TestAddNamesTheOverrideForASiblingNotOnTheHub(t *testing.T) {
	newSiblings(t)
	t.Chdir(appDir)

	code, out, errText := runCLI(t, cmdAdd, siblingName)
	if code == exitOK || !strings.Contains(errText, "rtly override "+siblingName+" ../zbase") {
		t.Fatal(code, out, errText)
	}
}

func TestOverrideTakesAShortNameAndShowsTheFolder(t *testing.T) { //nolint:paralleltest // t.Chdir
	const pkg = "github.com/acme/leaf"

	folder := filepath.Join(t.TempDir(), "leaf")

	err := os.Mkdir(folder, newDirPerm)
	if err != nil {
		t.Fatal(err)
	}

	leafHub(t)
	mustRun(t, cmdAdd, pkg+"@"+ver100)
	mustRun(t, cmdOverride, "leaf", folder)

	for _, command := range []string{cmdTree, cmdList} {
		if out := mustRun(t, command); !strings.Contains(out, folder) {
			t.Fatal(command, out)
		}
	}

	err = os.Remove(folder)
	if err != nil {
		t.Fatal(err)
	}

	code, _, errText := runCLI(t, cmdVerify)
	if code != exitOK || !strings.Contains(errText, folder+" of "+pkg+" is missing") {
		t.Fatal(code, errText)
	}

	mustRun(t, cmdOverride, flagRemove, "leaf")

	if out := mustRun(t, cmdOverride); out != noOverrides {
		t.Fatal(out)
	}
}
