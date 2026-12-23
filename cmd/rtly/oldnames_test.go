package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/pkgdir"
)

func oldProject(t *testing.T) {
	t.Helper()

	served := fetchtest.NewWith(t, "acme", "other", releasesOf(map[string][]byte{
		ver100: fetchtest.Tar(t),
	}))
	served.AddMoved(t, "acme/leaf", map[string][]byte{
		ver100: fetchtest.TarManifest(t, "module a\n", `{"license":"MIT"}`),
	})
	served.Advisories = `{"advisories":[]}`
	runHub(t, served)
	mustRun(t, cmdAdd, "github.com/acme/leaf")

	data, err := os.ReadFile("rtly.lock")
	if err != nil {
		t.Fatal(err)
	}

	var lines []string

	for line := range strings.SplitSeq(string(data), "\n") {
		if !strings.HasPrefix(line, "signed") && !strings.HasPrefix(line, "module") {
			lines = append(lines, strings.Replace(line, "github.com/", "", 1))
		}
	}

	writeFile(t, "rtly.lock", strings.Join(lines, "\n"))
	writeFile(t, "rtly.toml", "dependencies = [\"acme/leaf\"]\n")
}

func TestAnOldLockPassesLockedAndLockRewritesIt(t *testing.T) { //nolint:paralleltest // t.Chdir
	oldProject(t)
	freshClone(t)

	before := projectState(t)
	out := mustRun(t, cmdFetch, flagLocked)
	has(t, out, oldLockLine)

	freshClone(t)

	if after := mustRun(t, cmdFetch, flagLocked); !strings.Contains(after, oldLockLine) {
		t.Error(after)
	}

	has(t, before, "name = \"acme/leaf\"")
	has(t, projectState(t), "name = \"acme/leaf\"")

	code, out, errText := runCLI(t, cmdLock)
	if code != exitOK {
		t.Fatal(out, errText)
	}

	lacks(t, out, "up to date")
	has(
		t,
		errText,
		"Rewrote rtly.lock and rtly.toml with full names: commit them.",
		"rtly self update",
	)
	has(t, projectState(t), "name = \"github.com/acme/leaf\"")

	code, out, errText = runCLI(t, cmdLock)
	has(t, out, "rtly.lock is up to date.")
	lacks(t, errText, "Rewrote")

	if code != exitOK {
		t.Error(errText)
	}
}

func TestLockKeepsTheLineAndReadsALaidOutManifest(t *testing.T) { //nolint:paralleltest // t.Chdir
	oldProject(t)
	writeFile(t, "rtly.toml", "dependencies = [\"acme/leaf\"] # why\r\nmin_tier = \"signed\"\r\n")

	var pretty bytes.Buffer

	err := json.Indent(&pretty, []byte(manifestText(t, "me/thing", ver100)), "", "  ")
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, pack.ManifestFile, pretty.String())

	mustRun(t, cmdLock)
	has(t, readText(t, "rtly.toml"), "\"github.com/acme/leaf\"] # why\r\n")
	has(t, readText(t, pack.ManifestFile), "github.com/me/thing")

	writeFile(t, pack.ManifestFile, `{"name":"me/thing","mine":1}`)
	has(t, mustRun(t, cmdLock), "still has short names")
}

func TestVerifyMovesTheFoldersOfAnOlderRtly(t *testing.T) { //nolint:paralleltest // t.Chdir
	oldProject(t)

	owner := filepath.Join(".rtly", "pkgs", "acme")
	full := filepath.Join(".rtly", "pkgs", "github.com", "acme", "leaf")

	err := os.MkdirAll(owner, 0o750)
	if err == nil {
		err = os.Rename(full, filepath.Join(owner, "leaf"))
	}

	if err == nil {
		err = os.MkdirAll(filepath.Join(owner, "leaf", "0.9.0"), 0o750)
	}

	if err == nil {
		err = os.MkdirAll(filepath.Join(owner, "mine"), 0o750)
	}

	if err != nil {
		t.Fatal(err)
	}

	has(t, mustRun(t, cmdVerify), "Verified 1 package.")

	for path, want := range map[string]bool{
		filepath.Join(full, ver100):           true,
		filepath.Join(owner, "leaf", ver100):  false,
		filepath.Join(owner, "leaf", "0.9.0"): true,
		filepath.Join(owner, "mine"):          true,
	} {
		_, statErr := os.Stat(path)
		if (statErr == nil) != want {
			t.Error(path, "exists:", statErr == nil)
		}
	}
}

func TestListTreeAndAuditReadAnOldProject(t *testing.T) { //nolint:paralleltest // t.Chdir
	oldProject(t)

	pkgs := filepath.Join(".rtly", "pkgs")

	err := os.Rename(filepath.Join(pkgs, "github.com", "acme"), filepath.Join(pkgs, "acme"))
	if err != nil {
		t.Fatal(err)
	}

	before := projectState(t)
	commands := [][]string{{cmdList}, {cmdTree}, {cmdAudit}}

	for _, command := range commands {
		readsOldProject(t, command)
		readsOldProject(t, append(slices.Clone(command), flagJSON))
	}

	if after := projectState(t); after != before {
		t.Error(after)
	}

	mustRun(t, cmdLock)

	for _, command := range commands {
		_, _, errText := runCLI(t, command...)
		lacks(t, errText, oldLockLine)
	}
}

func readsOldProject(t *testing.T, args []string) {
	t.Helper()

	code, out, errText := runCLI(t, args...)
	if code != exitOK || !strings.HasSuffix(errText, oldLockLine+"\n") {
		t.Error(args, code, errText)
	}

	for _, unwanted := range []string{"rtly fetch", "not installed", "unknown", oldLockLine} {
		lacks(t, out, unwanted)
	}

	if slices.Contains(args, flagJSON) && !json.Valid([]byte(out)) {
		t.Error(args, out)
	}

	if args[0] != cmdAudit {
		has(t, out, "github.com/acme/leaf")
	}
}

func TestVerifyKeepsAnEditedOldCopy(t *testing.T) { //nolint:paralleltest // t.Chdir
	oldProject(t)

	old := filepath.Join(".rtly", "pkgs", "acme", "leaf", ver100)
	moved := filepath.Join(".rtly", "pkgs", "github.com", "acme", "leaf", ver100)

	err := os.CopyFS(old, os.DirFS(moved))
	if err != nil {
		t.Fatal(err)
	}

	put(t, filepath.Join(old, "mine.txt"), "mine")
	mustRun(t, cmdVerify)

	_, err = os.Stat(filepath.Join(old, "mine.txt"))
	if err != nil {
		t.Fatal(err)
	}
}

func TestRemoveBehindALinkKeepsTheUsersFiles(t *testing.T) { //nolint:paralleltest // t.Chdir
	runHub(t, signedHub(t, fetchtest.Tar(t)))
	mustRun(t, cmdAdd, "github.com/acme/app")

	pkgs := filepath.Join(".rtly", "pkgs")
	store := filepath.Join(t.TempDir(), "pkgs")

	err := os.Rename(pkgs, store)
	if err != nil {
		t.Skip("cannot move across volumes:", err)
	}

	link(t, store, pkgs)

	name := filepath.Join(store, "github.com", "acme", "app")
	put(t, filepath.Join(name, "mine.txt"), "mine")
	mustRun(t, cmdRemove, "github.com/acme/app")

	_, kept := os.Stat(filepath.Join(name, "mine.txt"))
	_, gone := os.Stat(filepath.Join(name, ver100))

	if kept != nil || !errors.Is(gone, os.ErrNotExist) {
		t.Fatal(kept, gone)
	}
}

func TestALinkWithoutATargetGetsOne(t *testing.T) { //nolint:paralleltest // t.Chdir
	runHub(t, signedHub(t, fetchtest.Tar(t)))
	mustRun(t, cmdAdd, "github.com/acme/app")

	pkgs := filepath.Join(".rtly", "pkgs")
	store := filepath.Join(t.TempDir(), "not", "there")

	err := errors.Join(os.RemoveAll(pkgs), os.MkdirAll(store, 0o700))
	if err != nil {
		t.Fatal(err)
	}

	link(t, store, pkgs)

	err = os.RemoveAll(filepath.Dir(store))
	if err != nil {
		t.Fatal(err)
	}

	mustRun(t, cmdFetch)

	_, err = os.Stat(filepath.Join(store, "github.com", "acme", "app", ver100))
	if err != nil || !pkgdir.Linked(pkgs) {
		t.Fatal(err)
	}
}

func TestALinkedPkgsFolderStaysALink(t *testing.T) { //nolint:paralleltest // t.Chdir
	oldProject(t)

	pkgs := filepath.Join(".rtly", "pkgs")
	store := filepath.Join(t.TempDir(), "pkgs")

	err := os.Rename(pkgs, store)
	if err != nil {
		t.Skip("cannot move across volumes:", err)
	}

	link(t, store, pkgs)

	for _, command := range []string{cmdVerify, cmdFetch} {
		_, out, errText := runCLI(t, command)
		if !pkgdir.Linked(pkgs) || !strings.Contains(out+errText, ".rtly/pkgs is a link") {
			t.Fatal(command, out, errText)
		}
	}
}

func TestLockLeavesNoShortNameInTheProjectFiles(t *testing.T) { //nolint:paralleltest // t.Chdir
	oldProject(t)
	writeFile(t, pack.ManifestFile, oldManifest(t))

	code, out, errText := runCLI(t, cmdLock)
	if code != exitOK {
		t.Fatal(out, errText)
	}

	has(t, errText, pack.ManifestFile, config.FileName, lock.FileName)

	for _, file := range []string{lock.FileName, config.FileName, pack.ManifestFile} {
		data, err := os.ReadFile(file) //nolint:gosec // a temp folder
		if err != nil || hasOldNames(file, data) || !hasFullNames(file, data) {
			t.Errorf("%s: %v %s", file, err, data)
		}
	}
}

func oldManifest(t *testing.T) string {
	t.Helper()

	hash := "sha256:" + strings.Repeat("0", 64)
	man := manifest.Manifest{
		Name: "acme/app", Version: ver100, Description: "App.", License: newLicense,
		Keywords: nil, Toolchain: hash, CacheKey: "", Deps: []manifest.Dep{},
		Files: []manifest.File{{Role: "source", Hash: hash, Size: 1}},
	}

	key, code := manifest.CacheKey(man)
	man.CacheKey = key

	data, err := manifest.Encode(man)
	if code != "" || err != nil {
		t.Fatal(code, err)
	}

	return string(data)
}
