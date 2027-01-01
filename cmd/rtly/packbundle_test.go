package main

import (
	"bytes"
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	argBundle    = "bundle"
	madeArchive  = "bundle/archive.tar.gz"
	leftOutLine  = "Left out of the archive"
	bundleWarned = "look like a packed bundle"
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

func TestPackedBundleInATagIsWhatPackGivesThere(t *testing.T) {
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
	if strings.Contains(signed, "bundle/claims.json") || strings.Contains(signed, bundleWarned) {
		t.Errorf("the signed bundle: %s", signed)
	}

	fromTag := saidBy(t, cmdPublish, flagDryRun)
	if !strings.Contains(
		fromTag,
		madeArchive+", bundle/claims.json and bundle/owner.sig "+bundleWarned,
	) {
		t.Errorf("publish from the tag said %q", fromTag)
	}

	packInto(t, argBundle)

	if !bytes.Equal(first, fileBytes(t, madeArchive)) {
		t.Fatalf("built from the tag it holds %s", packedNames(t, madeArchive))
	}

	if !bytes.Equal(claimed, fileBytes(t, "bundle/claims.json")) {
		t.Error("the claims differ")
	}
}

func TestPackIntoASourceFolderKeepsItsSource(t *testing.T) { //nolint:paralleltest // t.Chdir
	bundleProject(t)
	put(t, srcLib, "a source file\n")
	put(t, "src/notes.sig", "not a signature\n")
	packInto(t, "src")
	saidBy(t, "key", "new")
	saidBy(t, "sign", "src/archive.tar.gz", "-o", "src/mine.sig")

	said := packInto(t, "src")
	names := packedNames(t, "src/archive.tar.gz")

	for _, kept := range []string{srcLib, "src/notes.sig"} {
		if !strings.Contains(names, kept) {
			t.Errorf("lost %s: %s", kept, names)
		}
	}

	for _, left := range []string{"src/archive.tar.gz", "src/claims.json", "src/mine.sig"} {
		if strings.Contains(names, left) || !strings.Contains(said, left) {
			t.Errorf("%s: holds %s, said %q", left, names, said)
		}
	}
}

func TestPackDotLeavesOnlyItsBundleOut(t *testing.T) { //nolint:paralleltest // t.Chdir
	bundleProject(t)
	packInto(t, ".")
	first := fileBytes(t, "archive.tar.gz")

	saidBy(t, "key", "new")
	saidBy(t, "sign", "archive.tar.gz", "-o", "owner.sig")

	said := packInto(t, "."+string(filepath.Separator))
	if !strings.Contains(said, leftOutLine) || !strings.Contains(said, "owner.sig") {
		t.Errorf("said %q", said)
	}

	if !bytes.Equal(first, fileBytes(t, "archive.tar.gz")) {
		t.Fatalf("the second archive holds %s", packedNames(t, "archive.tar.gz"))
	}

	if names := packedNames(t, "archive.tar.gz"); !strings.Contains(names, "README.md") {
		t.Errorf("holds %s", names)
	}
}

func TestPublishWarnsOfABundleAmongTheFiles(t *testing.T) { //nolint:paralleltest // t.Chdir
	bundleProject(t)

	if said := saidBy(t, cmdPublish, flagDryRun); strings.Contains(said, bundleWarned) {
		t.Errorf("warned without a bundle: %s", said)
	}

	packInto(t, argBundle)

	if said := saidBy(t, cmdPublish, flagDryRun, flagJSON); !strings.Contains(said, bundleWarned) {
		t.Errorf("dry run --json said %q", said)
	}

	var out strings.Builder

	deps := env{
		stdin: strings.NewReader(""), stdout: &out, errlog: log.New(io.Discard, "", 0),
		progress: nil, client: nil, canPublish: false,
	}
	_, err := prepare(context.Background(), deps, &publishOpts{
		dir: ".", confirm: "", bundle: nil, yes: true, inCI: false, dryRun: false,
	})

	if !strings.Contains(out.String(), bundleWarned) {
		t.Errorf("a publish said %q, %v", out.String(), err)
	}

	packInto(t, "other")

	saidBy(t, "key", "new")
	saidBy(t, "sign", "other/archive.tar.gz", "-o", "other/mine.sig")
	packInto(t, "last")

	said := saidBy(t, cmdPublish, flagDryRun, flagArchive, "last/archive.tar.gz")
	if !strings.Contains(said, "other/claims.json and other/mine.sig "+bundleWarned) {
		t.Errorf("dry run --archive said %q", said)
	}
}

func TestDryRunWarnsOfAWrongConfirm(t *testing.T) { //nolint:paralleltest // t.Chdir
	bundleProject(t)
	put(t, "MODULE.bazel", "module(name = \"anywhere\")\n")
	git(t, "init", "-q")
	packInto(t, filepath.Join(t.TempDir(), argBundle))

	made := filepath.Join(t.TempDir(), "made")
	packInto(t, made)

	const warned = "would upload nothing"

	spec := anyName + "@" + anyVersion

	for _, run := range [][]string{
		{cmdPublish, flagDryRun},
		{cmdPublish, flagDryRun, flagAll},
		{cmdPublish, flagDryRun, flagArchive, filepath.Join(made, "archive.tar.gz")},
	} {
		for _, wrong := range []string{anyName + "@0.9.9", "garbage"} {
			code, out, errOut := runCLI(t, append(run, flagConfirm, wrong)...)
			if code != exitOK || !strings.Contains(out+errOut, "--confirm "+wrong) ||
				!strings.Contains(out+errOut, warned) {
				t.Errorf("%v %s: code %d, out %q, err %q", run, wrong, code, out, errOut)
			}
		}

		if said := saidBy(t, append(run, flagConfirm, spec)...); strings.Contains(said, warned) {
			t.Errorf("%v warned of the right one: %s", run, said)
		}
	}
}
