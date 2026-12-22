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

	_, _ = warnings{&out}.Write([]byte("Updated\n"))
	_, _ = painter{out: &out, colour: ""}.Write([]byte("Warning: x\n"))

	if out.String() != yellow+"Warning: x"+plain+"\n" {
		t.Fatalf("%q", out.String())
	}

	env := func(name string) string { return map[string]string{"NO_COLOR": "1"}[name] }
	if colourWanted(true, "linux", env) ||
		colourWanted(false, "linux", func(string) string { return "" }) {
		t.Fatal("colour")
	}
}

func TestQuietFetchPrintsNothing(t *testing.T) { //nolint:paralleltest // t.Chdir
	t.Chdir(t.TempDir())
	writeFile(t, "rtly.lock", "")

	code, out, errText := runCLI(t, cmdFetch, flagQuiet)
	if code != exitOK || out != "" {
		t.Fatal(code, out, errText)
	}
}
