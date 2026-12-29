package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestArchivePublishSendsTheFolder(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	off := newOffline(t)
	live := ownerHub(t, &off)
	signTo(t, off.archive, off.keyFile, off.sig)

	top := t.TempDir()
	t.Chdir(top)
	inRepo(t, "init", "-q")
	inRepo(t, "remote", "add", "origin", "https://github.com/acme/lib.git")
	put(t, filepath.Join("libs", "lib", "README.md"), "A library.\n")

	code, errText := publishTo(t, &off, flagSignature, off.sig, flagFolder, "./libs/../libs/lib/")
	if code != exitOK || len(live.Uploads) != 1 || live.Uploads[0].Folder != "libs/lib" {
		t.Fatalf("code %d, err %q, hub got %+v", code, errText, live.Uploads)
	}

	// A laptop's folder stays at home unless the repository is the package's own.
	inRepo(t, "remote", "set-url", "origin", "git@github.com:ada/dotfiles.git")

	code, errText = publishTo(t, &off, flagSignature, off.sig, flagFolder, "libs/lib")
	if code != exitOK || len(live.Uploads) != 2 || live.Uploads[1].Folder != "" {
		t.Fatalf("code %d, err %q, hub got %+v", code, errText, live.Uploads)
	}
}

func TestArchivePublishWithoutFolderIsUnchanged(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	off := newOffline(t)
	live := ownerHub(t, &off)
	signTo(t, off.archive, off.keyFile, off.sig)

	outside := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(outside))

	code, out, errText := runCLI(t, cmdPublish, flagArchive, off.archive, flagSignature, off.sig)
	if code != exitOK || strings.Contains(out, "git repository") || live.Uploads[0].Folder != "" {
		t.Fatalf("code %d, out %q, err %q, hub got %+v", code, out, errText, live.Uploads)
	}

	code, out, errText = runCLI(
		t, cmdPublish, flagArchive, off.archive, flagSignature, off.sig, flagFolder, outside,
	)
	if code != exitOK || !strings.Contains(out, "is not in a git repository") ||
		len(live.Uploads) != 2 || live.Uploads[1].Folder != "" {
		t.Fatalf("code %d, out %q, err %q, hub got %+v", code, out, errText, live.Uploads)
	}

	code, _, _ = runCLI(t, cmdPublish, flagFolder, outside)
	if code != exitUsage {
		t.Errorf("--folder without --archive: exit %d", code)
	}
}

func TestAMissingArchiveFolderIsSaid(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	off := newOffline(t)
	ownerHub(t, &off)
	signTo(t, off.archive, off.keyFile, off.sig)

	for _, args := range [][]string{{flagDryRun}, {flagSignature, off.sig}} {
		all := append(
			[]string{cmdPublish, flagArchive, off.archive, flagFolder, "nothere"},
			args...)

		code, out, errText := runCLI(t, all...)
		if code != exitOK || !strings.Contains(out+errText, "nothere is not there") {
			t.Fatalf("code %d, out %q, err %q", code, out, errText)
		}
	}
}
