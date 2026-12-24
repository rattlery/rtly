package main

import (
	"bytes"
	"io"
	"os"
	"slices"
	"testing"
)

func TestQuietAndColourRules(t *testing.T) {
	t.Parallel()

	args, quiet := takeQuiet([]string{cmdFetch, "-q"})
	if !quiet || !slices.Equal(args, []string{cmdFetch}) {
		t.Fatal(args, quiet)
	}

	var out bytes.Buffer

	_, dropped := warnings{&out}.Write([]byte("Updated\n"))
	_, kept := painter{out: &out}.Write([]byte("Warning: x\n"))

	if dropped != nil || kept != nil {
		t.Fatal(dropped, kept)
	}

	if out.String() != yellow+"Warning:"+plain+" x\n" {
		t.Fatalf("%q", out.String())
	}

	env := func(name string) string { return map[string]string{"NO_COLOR": "1"}[name] }
	unset := func(string) string { return "" }
	yes, no := func() bool { return true }, func() bool { return false }

	if colourWanted("linux", env, yes) || colourWanted("windows", unset, no) ||
		!colourWanted("windows", unset, yes) {
		t.Fatal("colour")
	}
}

func TestOneColourSchemeForNamesMarksAndHeadings(t *testing.T) {
	t.Parallel()

	for line, want := range map[string]string{
		"rtly: no":                       red + "rtly:" + plain + " no",
		"OK    hub":                      green + "OK" + plain + "    hub",
		"WARN  antt":                     yellow + "WARN" + plain + "  antt",
		"FAIL  files":                    red + "FAIL" + plain + "  files",
		"Versions:":                      bold + "Versions:" + plain,
		"Added github.com/a/b.c@1.0.0.":  "Added " + cyan + "github.com/a/b.c" + plain + "@1.0.0.",
		"see https://github.com/a/b now": "see https://github.com/a/b now",
	} {
		if got := paintLine(line); got != want {
			t.Errorf("%q: %q", line, got)
		}
	}

	args := []string{cmdList, flagJSON}
	if painted(args, os.Stdout) != io.Writer(os.Stdout) {
		t.Error("--json is painted")
	}
}

func TestQuietKeepsTheJSONOfAFailedAdd(t *testing.T) {
	t.Chdir(t.TempDir())

	code, out, errText := runCLI(t, cmdAdd, flagQuiet, flagJSON)

	failure, ok := replyOf(t, out)[keyError].(map[string]any)
	if code != exitUsage || !ok || failure["message"] == "" {
		t.Fatal(code, out, errText)
	}
}

func TestQuietFetchPrintsNothing(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "rtly.lock", "")

	code, out, errText := runCLI(t, cmdFetch, flagQuiet)
	if code != exitOK || out != "" {
		t.Fatal(code, out, errText)
	}
}
