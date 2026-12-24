package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/core/manifest"
)

func TestOverrideWithANameRtlyLockNoLongerUses(t *testing.T) { //nolint:paralleltest // t.Chdir
	const pkg = "github.com/acme/leaf"

	folder := t.TempDir()
	leafHub(t)
	mustRun(t, cmdAdd, pkg+"@"+ver100)
	mustRun(t, cmdOverride, pkg, folder)

	rc := filepath.Join(".rtly", "override.bazelrc")
	writeFile(
		t,
		rc,
		strings.ReplaceAll(read(t, rc), "rtly_github.com_acme_leaf=", "rtly_acme_leaf="),
	)

	fix := "Run rtly override " + pkg + " " + folder

	for _, args := range [][]string{{cmdVerify}, {cmdSBOM}, {cmdLock, flagCheck}} {
		if _, _, errText := runCLI(t, args...); !strings.Contains(errText, fix) ||
			strings.Contains(errText, "uses a local folder") {
			t.Fatal(args, errText)
		}
	}

	if out := mustRun(t, cmdOverride); !strings.Contains(out, fix) {
		t.Fatal(out)
	}

	mustRun(t, cmdOverride, pkg, folder)

	if out := mustRun(t, cmdOverride); strings.Contains(out, fix) {
		t.Fatal(out)
	}
}

func TestBumpTidyAndAddToWithAnOverride(t *testing.T) { //nolint:paralleltest // t.Chdir
	folder := t.TempDir()
	wireHub(t)
	writeFile(t, "rattlery.json", `{"name":"github.com/acme/mine","version":"1.0.0"}`)
	writeFile(t, "BUILD.bazel", "rattle_library(\n    name = \"app\",\n    deps = [],\n)\n")
	mustRun(t, cmdOverride, oneName, folder)
	mustRun(t, cmdAdd, oneName, flagTo, ":app")

	if got := read(t, "BUILD.bazel"); !strings.Contains(got, "@rtly_") {
		t.Fatal(got)
	}

	mustRun(t, cmdBump, "patch", flagOffline)
	writeFile(t, "BUILD.bazel", "")
	mustRun(t, cmdTidy, flagFix, flagOffline)

	if out := mustRun(t, cmdOverride); out != noOverrides {
		t.Fatal(out)
	}
}

func TestPublishSaysAnOverrideOnlyWhereThePackageNeedsIt(t *testing.T) {
	const used = "takes github.com/acme/leaf from a local folder"

	folder := t.TempDir()
	allRepo(
		t,
		&allHub{sent: 0, refused: 0, unlogged: 0, released: nil, down: "", status: 0, lists: ""},
	)

	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	t.Chdir(base)
	mustRun(t, cmdOverride, "github.com/acme/leaf", folder)
	t.Chdir(top)

	if _, out := publishHere(t, flagDryRun, base); strings.Contains(out, "from a local folder") {
		t.Fatal(out)
	}

	dependOn(t, filepath.Join(base, "rattlery.json"), "github.com/acme/leaf")

	for _, args := range [][]string{{flagDryRun, base}, {flagAll, flagDryRun}} {
		if _, out := publishHere(t, args...); strings.Count(out, used) != 1 {
			t.Fatal(args, out)
		}
	}
}

func dependOn(t *testing.T, path, pkg string) {
	t.Helper()

	man, code := manifest.Parse([]byte(read(t, path)))
	if code != "" {
		t.Fatal(code)
	}

	man.Deps = []manifest.Dep{{Name: pkg, Version: ver100, Manifest: manifest.Hash([]byte(pkg))}}

	man.CacheKey, code = manifest.CacheKey(man)
	if code != "" {
		t.Fatal(code)
	}

	raw, err := manifest.Encode(man)
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, path, string(raw))
}
