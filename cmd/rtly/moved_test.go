package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
)

func TestFunctionsOfEveryLibraryAreRead(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	for name, text := range map[string]string{
		bareBuild: "load(\"@rattle//bazel:rules.bzl\", \"rattle_library\")\n" +
			"rattle_library(name = \"hex\")\n",
		"src/lib.rs":   "mod all;\n",
		"src/all.rs":   "pub fn encode() {}\n",
		"MODULE.bazel": "module(name = \"hex\")\n",
	} {
		full := filepath.Join(dir, filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(full), 0o750)
		if err == nil {
			err = os.WriteFile(full, []byte(text), 0o600)
		}

		if err != nil {
			t.Fatal(err)
		}
	}

	if got := functionsIn(dir); !slices.Equal(got, []string{"hex::all::encode"}) {
		t.Errorf("%v", got)
	}

	if got := functionsPacked([]byte("no archive")); got != nil {
		t.Errorf("%v from no archive", got)
	}
}

//nolint:paralleltest // t.Chdir and a hub
func TestDiffNamesAMoveOnlyWhereTheSourceShowsIt(t *testing.T) {
	const row = `{"properties":[{"name":"a","status":"proved","covers":%q}]}`

	release := func(covers, root string) fetchtest.Release {
		return fetchtest.Release{
			Time: time.Time{}, Claims: fmt.Sprintf(row, covers),
			Data: fetchtest.TarFiles(t, "", "name = \"x\"\n", map[string]string{
				bareBuild:    "rattle_library(name = \"hex\")\n",
				"src/lib.rs": root,
				"src/all.rs": "pub fn encode() {}\n",
			}),
		}
	}
	served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100:    release("hex::encode", "pub fn encode() {}\n"),
		nextPatch: release("hex::all::encode", "mod all;\n"),
		"1.0.2":   release("hex::all::encode", "mod all;\npub fn encode() {}\n"),
	})
	runHub(t, served)

	has(t, mustRun(t, cmdDiff, libName, ver100, nextPatch), "moved to hex::all::encode")

	if said := mustRun(t, cmdDiff, libName, ver100, "1.0.2"); strings.Contains(said, "moved to") {
		t.Errorf("%q", said)
	}
}

func TestAMoveIsNotALossBeforePublishing(t *testing.T) { //nolint:paralleltest // t.Chdir
	fangProject(t, "")

	live := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {
			Time: time.Now(), Data: fetchtest.Tar(t),
			Claims: `{"properties":[{"name":"a","status":"proved","covers":"fang::take"}]}`,
		},
	})

	deps := testEnv(new(bytes.Buffer))
	deps.client = &hub.Client{Base: live.Server.URL, HTTP: live.Server.Client()}

	claimed := []byte(`{"properties":[{"name":"a","status":"proved","covers":"fang::all::take"}]}`)
	said := func() string {
		return strings.Join(
			weakerThanEarlier(t.Context(), deps, libName, nextPatch)(claimed, inFolder(".")), " ")
	}

	put(t, "src/all.rs", "pub fn take() {}\n")
	put(t, "src/lib.rs", "mod all;\n")

	if got := said(); got != "" {
		t.Errorf("moved: %q", got)
	}

	put(t, "src/lib.rs", "mod all;\npub fn take() {}\n")

	if got := said(); !strings.Contains(got, "changes contracts") {
		t.Errorf("a lookalike: %q", got)
	}
}
