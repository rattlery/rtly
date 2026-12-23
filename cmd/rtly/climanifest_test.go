package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectIsFoundUpwards(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "rtly.toml"), "dependencies = []\n")
	put(t, filepath.Join(root, "sub", "keep"), "")
	put(t, filepath.Join(root, "other", "MODULE.bazel"), appModule)
	t.Chdir(filepath.Join(root, "sub"))

	out := new(bytes.Buffer)
	back := enterProject(cmdList, out)

	_, err := os.Stat("rtly.toml")
	if err != nil || !strings.Contains(out.String(), "Using the project in ") {
		t.Fatal(out.String(), err)
	}

	back()
	t.Chdir(filepath.Join(root, "other"))
	out.Reset()
	enterProject(cmdAdd, out)()
	t.Chdir(root)
	enterProject(cmdAdd, out)()

	if out.Len() != 0 {
		t.Fatal(out.String())
	}
}

func TestMissingLockNamesLockWhenTheManifestListsPackages(t *testing.T) {
	t.Chdir(t.TempDir())
	put(t, "rtly.toml", "dependencies = [\"acme/lib\"]\n")

	err := needLock()
	if err == nil || !strings.Contains(err.Error(), "run rtly lock") {
		t.Fatal(err)
	}
}

func TestStaleLockIsWarnedAbout(t *testing.T) {
	t.Chdir(t.TempDir())
	put(t, "rtly.lock", "")
	put(t, "rtly.toml", "dependencies = [\"acme/lib\"]\n")

	out := new(bytes.Buffer)
	deps := env{
		stdin: nil, stdout: out, errlog: nil, client: nil,
		canPublish: false, progress: io.Discard,
	}

	stale, err := warnStale(deps)
	if err != nil || !stale ||
		!strings.Contains(out.String(), "is in rtly.toml and not in rtly.lock") {
		t.Fatal(stale, err, out.String())
	}
}
