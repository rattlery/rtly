package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const (
	bumpFrom     = "1.2.3"
	bumpedMinor  = "1.3.0"
	bumpModule   = "module(name = \"lib\", version = \"1.0.0\") # ours\n"
	bumpManifest = "{\n  \"name\": \"github.com/acme/lib\",\n  \"version\": \"1.0.0\",\n" +
		"  \"deps\": [{\"version\": \"1.0.0\"}]\n}\n"
)

func bumpFolder(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	writeFile(t, moduleFile, bumpModule)
	writeFile(t, "rattlery.json", bumpManifest)
}

func contents(t *testing.T, name string) string {
	t.Helper()

	raw, err := os.ReadFile(name) //nolint:gosec // a test folder
	if err != nil {
		t.Fatal(err)
	}

	return string(raw)
}

func TestBumpWritesBothAndKeepsTheLayout(t *testing.T) { //nolint:paralleltest // t.Chdir
	bumpFolder(t)
	inRepo(t, "init", "-q")

	code, out, errText := runCLI(t, cmdBump, bumpMinor)
	if code != exitOK || !strings.Contains(out, "1.0.0 -> 1.1.0") ||
		!strings.Contains(
			out,
			"git tag v1.1.0",
		) || !strings.Contains(out, "git push origin v1.1.0") {
		t.Fatalf("code %d, out %q, err %q", code, out, errText)
	}

	want := strings.Replace(bumpManifest, "\"1.0.0\"", "\"1.1.0\"", 1)
	if got := contents(t, "rattlery.json"); got != want {
		t.Errorf("manifest: %q", got)
	}

	if got := contents(t, moduleFile); got != strings.Replace(bumpModule, ver100, "1.1.0", 1) {
		t.Errorf("module: %q", got)
	}

	_, out, _ = runCLI(t, cmdBump, "2.0.0-rc.1", flagJSON)
	if !strings.Contains(out, `"version": "2.0.0-rc.1"`) ||
		!strings.Contains(out, `"tag": "v2.0.0-rc.1"`) {
		t.Errorf("json: %q", out)
	}
}

func TestBumpChangesBothOrNeither(t *testing.T) { //nolint:paralleltest // t.Chdir
	bumpFolder(t)

	err := os.Chmod("rattlery.json", 0o400)
	if err != nil {
		t.Fatal(err)
	}

	code, _, errText := runCLI(t, cmdBump, bumpPatch)
	if code != exitRefused || contents(t, moduleFile) != bumpModule {
		t.Errorf("code %d, err %q, module %q", code, errText, contents(t, moduleFile))
	}
}

func TestBumpCountsAsSemverSays(t *testing.T) {
	t.Parallel()

	for _, test := range [][3]string{
		{bumpFrom, bumpPatch, "1.2.4"},
		{bumpFrom, bumpMinor, bumpedMinor},
		{bumpFrom, bumpMajor, ver200},
		{"1.2.3-rc.1", bumpPatch, bumpFrom},
		{"1.2.3-rc.1", bumpMinor, bumpedMinor},
		{"1.3.0-rc.1", bumpMinor, bumpedMinor},
		{"2.0.0-rc.1", bumpMajor, ver200},
		{"2.1.0-rc.1", bumpMajor, "3.0.0"},
		{"1.2.3+a-b", bumpPatch, "1.2.4"},
		{bumpFrom, "v1.5.0", "1.5.0"},
		{bumpFrom, "1.5", ""},
		{bumpFrom, "01.5.0", ""},
	} {
		got, err := nextVersion(test[0], test[1])
		if got != test[2] || (err == nil) != (test[2] != "") {
			t.Errorf("%v: got %q, %v", test, got, err)
		}
	}
}

func TestBumpWarnsOnAWeakerPatch(t *testing.T) { //nolint:paralleltest // t.Chdir
	for level, warned := range map[string]bool{bumpPatch: true, bumpMinor: false} {
		bumpFolder(t)
		writeFile(t, "BUILD.bazel", "rattle_library(name = \"lib\", srcs = [\"lib.rt\"])\n")
		writeFile(t, "lib.rt", "pub fn one() -> nat { 1 }\n")
		pointAt(t, fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
			ver100: {Time: time.Now(), Claims: claimsNaming("lib::gone"), Data: nil},
		}))

		_, out, errText := runCLI(t, cmdBump, level)
		if strings.Contains(out, weakerThan+"1.0.0 (lib::gone): 1.1.0 would fit") != warned {
			t.Errorf("%s: out %q, err %q", level, out, errText)
		}
	}
}
