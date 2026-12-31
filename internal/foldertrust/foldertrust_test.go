package foldertrust_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/foldertrust"
)

// ownConfig gives the test a config folder of its own, and a folder to make projects in.
func ownConfig(t *testing.T) string {
	t.Helper()

	home := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(name, home)
	}

	return t.TempDir()
}

func folder(t *testing.T, parts ...string) string {
	t.Helper()

	dir := filepath.Join(parts...)

	err := os.MkdirAll(dir, 0o700)
	if err != nil {
		t.Fatal(err)
	}

	return dir
}

// link makes from point to the folder target: a junction on Windows, which needs no privilege.
func link(t *testing.T, target, from string) {
	t.Helper()

	var err error

	if runtime.GOOS == "windows" {
		//nolint:gosec // paths of the test
		made := exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J", from, target)
		err = made.Run()
	} else {
		err = os.Symlink(target, from)
	}

	if err != nil {
		t.Fatal(err)
	}
}

func trust(t *testing.T, dir string) {
	t.Helper()

	_, err := foldertrust.Add(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
}

func covered(t *testing.T, dirs ...string) {
	t.Helper()

	for _, dir := range dirs {
		if !foldertrust.Covers(dir) {
			t.Error("not covered:", dir)
		}
	}
}

func uncovered(t *testing.T, dirs ...string) {
	t.Helper()

	for _, dir := range dirs {
		if foldertrust.Covers(dir) {
			t.Error("covered:", dir)
		}
	}
}

//nolint:paralleltest // ownConfig sets the environment
func TestAProjectCannotClaimTrust(t *testing.T) {
	project := folder(t, ownConfig(t), "project")
	claim := []byte(`[` + quoted(project) + `]`)

	for _, name := range []string{"trusted-folders.json", "rtly", ".rtly", ".config/rtly"} {
		at := filepath.Join(project, filepath.FromSlash(name))
		if filepath.Ext(name) != ".json" || name == ".rtly" {
			at = filepath.Join(folder(t, at), "trusted-folders.json")
		}

		err := os.WriteFile(at, claim, 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	uncovered(t, project)
}

func quoted(path string) string { return `"` + strings.ReplaceAll(path, `\`, `\\`) + `"` }

//nolint:paralleltest // ownConfig sets the environment
func TestTrustCoversWhatIsInsideAndNothingElse(t *testing.T) {
	base := ownConfig(t)
	project := folder(t, base, "work", "app")
	inside := folder(t, project, "src", "deep")
	sibling := folder(t, base, "work", "app-evil")
	other := folder(t, base, "work", "ap")

	uncovered(t, project)
	trust(t, project)
	covered(t, project, inside)
	uncovered(t, filepath.Dir(project), base, sibling, other,
		filepath.Join(project, ".."), filepath.Join(project, "..", "app-evil"),
		filepath.Join(project, "not", "there"))
}

//nolint:paralleltest // ownConfig sets the environment
func TestALinkOutOfATrustedFolderIsNotCovered(t *testing.T) {
	base := ownConfig(t)
	project := folder(t, base, "project")
	outside := folder(t, base, "outside", "sub")
	link(t, filepath.Dir(outside), filepath.Join(project, "out"))
	trust(t, project)

	uncovered(t, filepath.Join(project, "out"), filepath.Join(project, "out", "sub"))
}

//nolint:paralleltest // ownConfig sets the environment
func TestALinkToATrustedFolderIsTheSameFolder(t *testing.T) {
	base := ownConfig(t)
	project := folder(t, base, "project")
	alias := filepath.Join(base, "alias")
	link(t, project, alias)

	change, err := foldertrust.Add(t.Context(), alias)
	if err != nil || !change.Done || filepath.Base(change.Folder) != "project" {
		t.Fatal(change, err)
	}

	covered(t, project, alias)
}

//nolint:paralleltest // ownConfig sets the environment
func TestALinkPutWhereATrustedFolderWasIsNotCovered(t *testing.T) {
	base := ownConfig(t)
	project := folder(t, base, "project")
	other := folder(t, base, "other")
	trust(t, project)

	err := os.Remove(project)
	if err != nil {
		t.Fatal(err)
	}

	link(t, other, project)
	uncovered(t, project, other)
}

//nolint:paralleltest // ownConfig sets the environment
func TestLetterCaseFollowsTheFileSystem(t *testing.T) {
	base := ownConfig(t)
	project := folder(t, base, "project")
	trust(t, project)

	upper := filepath.Join(filepath.Dir(project), "PROJECT")
	_, err := os.Stat(upper)
	insensitive := err == nil

	if !insensitive {
		folder(t, upper)
	}

	if got := foldertrust.Covers(upper); got != insensitive {
		t.Error("another letter case:", got)
	}
}

//nolint:paralleltest // ownConfig sets the environment
func TestOnlyTheListedFolderIsTakenBack(t *testing.T) {
	project := folder(t, ownConfig(t), "project")
	inside := folder(t, project, "inside")
	trust(t, project)

	again, err := foldertrust.Add(t.Context(), project)
	if err != nil || again.Done {
		t.Error("added twice", err)
	}

	change, err := foldertrust.Remove(t.Context(), inside)
	if err != nil || change.Done || change.Cover == "" {
		t.Error("inside:", change, err)
	}

	covered(t, project)
}

//nolint:paralleltest // ownConfig sets the environment
func TestTrustOfAFolderThatIsGoneIsTakenBack(t *testing.T) {
	project := folder(t, ownConfig(t), "project")
	trust(t, project)

	err := os.RemoveAll(project)
	if err != nil {
		t.Fatal(err)
	}

	change, err := foldertrust.Remove(t.Context(), project)
	list, listErr := foldertrust.List()

	if err != nil || listErr != nil || !change.Done || len(list) != 0 {
		t.Error(change, list, err, listErr)
	}
}

//nolint:paralleltest // ownConfig sets the environment
func TestABrokenListTrustsNothingAndIsKept(t *testing.T) {
	project := folder(t, ownConfig(t), "project")
	trust(t, project)

	name, err := foldertrust.File()
	if err == nil {
		err = os.WriteFile(name, []byte("{"), 0o600)
	}

	if err != nil {
		t.Fatal(err)
	}

	uncovered(t, project)

	_, err = foldertrust.Add(t.Context(), project)
	kept, readErr := os.ReadFile(name) //nolint:gosec // a file of the test

	if err == nil || readErr != nil || string(kept) != "{" {
		t.Error(err, readErr, string(kept))
	}
}
