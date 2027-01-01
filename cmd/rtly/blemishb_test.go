package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestCheckAndTestFailingEarlyAnswerInJSON(t *testing.T) {
	t.Chdir(t.TempDir())

	for _, name := range []string{cmdCheck, cmdTest} {
		code, out, errText := runCLI(t, name, flagJSON)
		if code == exitOK {
			t.Fatal(out, errText)
		}

		failed, ok := replyOf(t, out)[keyError].(map[string]any)
		if !ok || failed["message"] == "" {
			t.Fatal(name, out)
		}
	}
}

func TestJSONKeepsAngleBrackets(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer

	err := printJSON(&out, map[string]string{"signature": "fn a() -> Vec<u8>"})
	if err != nil {
		t.Fatal(err)
	}

	has(t, out.String(), "-> Vec<u8>")
	has(t, laidOut(out.Bytes(), "Warning: x.\n"), "-> Vec<u8>")
}

func TestAddInJSONMarksWhatWasThere(t *testing.T) { //nolint:paralleltest // t.Chdir and a hub
	twoPackages(t)

	for _, present := range []bool{false, true} {
		rows, listed := replyOf(t, mustRun(t, cmdAdd, leafName, flagJSON))["added"].([]any)
		if !listed || len(rows) != 1 {
			t.Fatal(rows, listed)
		}

		row, isRow := rows[0].(map[string]any)
		if !isRow || row["name"] != leafName || (row["already_present"] != nil) != present {
			t.Fatal(present, rows)
		}
	}
}

//nolint:paralleltest // t.Chdir and a hub
func TestOneLicenceNoteNamesEveryPackageOfIt(t *testing.T) {
	const odd = `{"license":"PolyForm-Small-Business-1.0.0"}`

	served := settleHub(t)
	for name, manifest := range map[string]string{
		"github.com/acme/one": odd,
		"github.com/acme/two": odd,
		"github.com/acme/top": `{"license":"MIT","deps":[` +
			`{"name":"github.com/acme/one","version":"1.0.0"},` +
			`{"name":"github.com/acme/two","version":"1.0.0"}]}`,
	} {
		served.AddReleases(t, name, releasesOf(map[string][]byte{
			ver100: fetchtest.TarManifest(t, "module m\n", manifest),
		}))
	}

	out := mustRun(t, cmdAdd, "github.com/acme/top")
	if strings.Count(out, "Note: ") != 1 {
		t.Fatal(out)
	}

	has(t, out, "Note: github.com/acme/one@1.0.0, github.com/acme/two@1.0.0 have licence "+
		"PolyForm-Small-Business-1.0.0, which is not OSI or FSF approved: read their terms.")
}

//nolint:paralleltest // t.Chdir and a hub
func TestAMissingVersionMarksTheYankedOnes(t *testing.T) {
	served := settleHub(t)
	served.Yank(leafName, ver100)

	code, _, errText := runCLI(t, cmdAdd, leafName+"@9.9.9")
	if code == exitOK {
		t.Fatal(errText)
	}

	has(t, errText, ver100+" (yanked)")

	if strings.Contains(errText, ver110+" (yanked)") {
		t.Fatal(errText)
	}
}

func TestInitNamesABadNameFirst(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "notes.txt", "x")

	var out strings.Builder

	code := run(
		windowsHost(),
		[]string{cmdInit, flagName, "notaname"},
		strings.NewReader(""),
		&out,
		&out,
	)
	if code == exitOK || code == exitUnsupported {
		t.Fatal(code, out.String())
	}

	has(t, out.String(), flagName+" is not valid: ")

	if strings.Contains(out.String(), "(NAME)") {
		t.Fatal(out.String())
	}
}

func TestInitNamesABadValueFirst(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "notes.txt", "x")

	for flag, value := range map[string]string{
		flagVersion: "banana", flagLicense: "no such licence", flagKeywords: "Not A Keyword!",
		flagToolchain: "abc", flagDescription: "two\nlines",
	} {
		code, out, errText := runCLI(t, cmdInit, flag, value)
		if code == exitOK || strings.Contains(out+errText, "publishing is not possible") {
			t.Fatal(flag, code, out, errText)
		}

		has(t, errText, flag+" is not valid: ")
	}

	for flag, value := range map[string]string{flagName: "github.com/me/my_lib", flagVersion: "v1.0"} {
		_, out, errText := runCLI(t, cmdInit, flag, value)
		if strings.Contains(out+errText, " is not valid: ") {
			t.Fatal(flag, out, errText)
		}
	}
}

func TestNewSaysANameWasLowercased(t *testing.T) {
	t.Chdir(t.TempDir())

	has(t, mustRun(t, cmdNew, "MyApp"), "names are lowercase, so MyApp became myapp")
	has(t, mustRun(t, cmdNew, "github.com/Acme/MyLib"),
		"names are lowercase, so github.com/Acme/MyLib became github.com/acme/mylib")
}
