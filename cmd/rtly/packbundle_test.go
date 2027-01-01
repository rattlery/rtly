package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	argBundle   = "bundle"
	madeArchive = "bundle/archive.tar.gz"
	leftOutLine = "Left out of the archive"
)

func bundleProject(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("RTLY_HUB", deadAddress)
	t.Setenv("RTLY_KEY", filepath.Join(t.TempDir(), "owner.key"))
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	put(t, "rattlery.json", manifestText(t, anyName, anyVersion))
	put(t, "README.md", "# A library\n")
	put(t, "LICENSE", "text\n")
}

func packInto(t *testing.T, out string) string {
	t.Helper()

	code, said, errOut := runCLI(
		t,
		cmdPack,
		flagOut,
		out,
		flagName,
		anyName,
		flagVersion,
		anyVersion,
		flagDescription,
		"Library",
		flagLicense,
		aLicense,
		flagToolchain,
		newestHash,
	)
	if code != exitOK {
		t.Fatalf("pack: code %d, out %q, err %q", code, said, errOut)
	}

	return said
}

func fileBytes(t *testing.T, name string) []byte {
	t.Helper()

	raw, err := os.ReadFile(name) //nolint:gosec // a file of the test
	if err != nil {
		t.Fatal(err)
	}

	return raw
}

func packedNames(t *testing.T, archive string) string {
	t.Helper()

	files, _, err := archiveFiles(fileBytes(t, archive))
	if err != nil {
		t.Fatal(err)
	}

	names := make([]string, 0, len(files))
	for _, file := range files {
		names = append(names, file.Path)
	}

	return strings.Join(names, " ")
}

func saidBy(t *testing.T, args ...string) string {
	t.Helper()

	code, out, errOut := runCLI(t, args...)
	if code != exitOK {
		t.Fatalf("%v: code %d, out %q, err %q", args, code, out, errOut)
	}

	return out + errOut
}

func TestPackedBundleInATagIsWhatPackGivesThere(t *testing.T) { //nolint:paralleltest // t.Chdir
	bundleProject(t)

	if said := packInto(t, argBundle); strings.Contains(said, leftOutLine) {
		t.Errorf("first pack left something out: %s", said)
	}

	first, claimed := fileBytes(t, madeArchive), fileBytes(t, "bundle/claims.json")

	saidBy(t, "key", "new")
	saidBy(t, "sign", madeArchive, "-o", "bundle/owner.sig")

	said := packInto(t, argBundle)
	if strings.Count(said, leftOutLine) != 1 || !strings.Contains(said, "bundle/owner.sig") {
		t.Errorf("second pack said %q", said)
	}

	if !bytes.Equal(first, fileBytes(t, madeArchive)) {
		t.Fatalf("the second archive holds %s", packedNames(t, madeArchive))
	}

	git(t, "init", "-q")
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "release")
	git(t, "tag", "v1.0.0")

	clone := filepath.Join(t.TempDir(), "tagged")
	git(t, "clone", "-q", "--branch", "v1.0.0", ".", clone)
	t.Chdir(clone)

	signed := saidBy(t, cmdPublish, flagDryRun, flagArchive, madeArchive,
		flagSignature, "bundle/owner.sig")
	if strings.Contains(signed, "bundle/claims.json") {
		t.Errorf("the signed bundle: %s", signed)
	}

	packInto(t, argBundle)

	if !bytes.Equal(first, fileBytes(t, madeArchive)) {
		t.Fatalf("built from the tag it holds %s", packedNames(t, madeArchive))
	}

	if !bytes.Equal(claimed, fileBytes(t, "bundle/claims.json")) {
		t.Error("the claims differ")
	}
}

func TestPackDotLeavesOnlyItsTwoFilesOut(t *testing.T) { //nolint:paralleltest // t.Chdir
	bundleProject(t)
	packInto(t, ".")
	first := fileBytes(t, "archive.tar.gz")

	said := packInto(t, "."+string(filepath.Separator))
	if !strings.Contains(said, leftOutLine) {
		t.Errorf("said %q", said)
	}

	if !bytes.Equal(first, fileBytes(t, "archive.tar.gz")) {
		t.Fatalf("the second archive holds %s", packedNames(t, "archive.tar.gz"))
	}

	if names := packedNames(t, "archive.tar.gz"); !strings.Contains(names, "README.md") {
		t.Errorf("holds %s", names)
	}
}
