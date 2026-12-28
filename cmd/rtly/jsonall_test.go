package main

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
)

func TestFetchAndRemoveTakeJSON(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "rtly.lock", lockedLib)

	code, out, errText := runCLI(t, cmdRemove, libName, flagJSON)
	if code != exitOK || !strings.Contains(out, `"removed"`) {
		t.Fatal(code, out, errText)
	}

	code, out, errText = runCLI(t, cmdFetch, flagJSON)
	if code != exitOK || !strings.HasPrefix(out, "{") {
		t.Fatal(code, out, errText)
	}
}

func TestAddSeveralListsEveryPackageInJSON(t *testing.T) {
	t.Parallel()

	client, err := fetch.New("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}

	out := map[string]any{}
	deps := env{stdout: replyInto(io.Discard, out)} //nolint:exhaustruct_v5 // only stdout is read

	for _, name := range []string{"a/one", "a/two"} {
		row := fetch.Result{Name: name} //nolint:exhaustruct_v5 // a name is enough
		reportAdded(t.Context(), deps, client, []fetch.Result{row}, lock.File{Packages: nil})
	}

	rows, ok := out["added"].([]any)
	if !ok || len(rows) != 2 {
		t.Fatal(out)
	}
}

func TestRefusedJSONFlagIsNamed(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{cmdWhoami, flagJSON},
		{cmdYank, flagJSON, fooBarOne},
		{cmdSelf, cmdUpdate, flagJSON},
	} {
		code, _, errText := runCLI(t, args...)
		if code != exitUsage || !strings.Contains(errText, "unknown flag --json") {
			t.Error(args, code, errText)
		}
	}
}

func TestRefusalsReplyInJSON(t *testing.T) {
	t.Chdir(t.TempDir())

	for _, args := range [][]string{
		{cmdDoctor, flagJSON, flagFix},
		{cmdList, flagJSON, flagFix},
	} {
		code, out, errText := runCLI(t, args...)
		if code != exitUsage || !strings.Contains(out, `"usage"`) {
			t.Error(args, code, out, errText)
		}
	}
}

func TestInitWrongLicenceExitsAsHelpSays(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "lib.rt", "")

	code, _, errText := runCLI(t, cmdInit, "--name", "github.com/acme/x", "--description", "d",
		"--license", "Foo", "--toolchain", "sha256:"+strings.Repeat("a", 64))

	want := exitUnsupported
	if hostCanPublish(context.Background()) {
		want = exitRefused
	}

	if code != want || !strings.Contains(errText, "--license") {
		t.Fatal(code, errText)
	}
}

func TestEmptyLockKeepsItsJSONKeys(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "rtly.lock", lockedLib)

	runCLI(t, cmdRemove, libName)

	for command, want := range map[string]string{
		cmdUpdate: `"updated": []`,
		"fetch":   `"fetched": 0`,
		cmdSBOM:   `"bomFormat"`,
	} {
		code, out, errText := runCLI(t, command, flagJSON)
		if code != exitOK || !strings.Contains(out, want) {
			t.Error(command, code, out, errText)
		}
	}
}
