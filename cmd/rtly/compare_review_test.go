package main

import (
	"strings"
	"testing"
)

func TestCompareOfflineNamesNoDownload(t *testing.T) {
	got := ownFresh(t)
	compareBuild(t, "rattle", anttTool)
	t.Setenv("RTLY_OFFLINE", "1")

	_, err := compared(t, got)
	if err == nil || !strings.Contains(err.Error(), "run rtly toolchain compare without it") ||
		strings.Contains(got.errs.String(), "Downloading") {
		t.Fatal(err, got.errs)
	}
}

//nolint:paralleltest // Chdir
func TestCompareSaysTheSizeTheCommitAndTheInstalledVersion(t *testing.T) {
	got := ownFresh(t)
	compareBuild(t, "another", anttTool)

	_, err := compared(t, got)
	if err != nil || !strings.Contains(got.errs.String(), " unpacked) to read its hashes.") {
		t.Fatal(err, got.errs)
	}

	err = toolchainCmd(got.ctx(), got.deps, []string{"install"})
	if err != nil {
		t.Fatal(err)
	}

	said, err := compared(t, got)
	if err != nil || !strings.Contains(said, "another Rattle commit, system or folder path") ||
		!strings.Contains(said, "a newer one may be published: rtly info ") {
		t.Fatal(err, said)
	}
}

//nolint:paralleltest // Chdir
func TestHelpSaysWhatCompareDoes(t *testing.T) {
	said := mustRun(t, cmdHelp, cmdToolchain)
	for _, part := range []string{"compare hashes your own", "asks before it downloads ours", "different means"} {
		if !strings.Contains(said, part) {
			t.Error(part, said)
		}
	}
}
