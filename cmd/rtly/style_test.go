package main

import (
	"bytes"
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
	_, kept := painter{out: &out, colour: ""}.Write([]byte("Warning: x\n"))

	if dropped != nil || kept != nil {
		t.Fatal(dropped, kept)
	}

	if out.String() != yellow+"Warning: x"+plain+"\n" {
		t.Fatalf("%q", out.String())
	}

	env := func(name string) string { return map[string]string{"NO_COLOR": "1"}[name] }
	if colourWanted("linux", env) ||
		colourWanted("windows", func(string) string { return "" }) {
		t.Fatal("colour")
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
