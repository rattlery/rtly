package main

import (
	"os"
	"strings"
	"testing"
)

func TestReadmeCarriesTheHelpExitCodeTable(t *testing.T) {
	t.Parallel()

	readme, err := os.ReadFile("../../docs/usage.md")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(readme), exitCodesText()) {
		t.Fatal("docs/usage.md does not carry the exit-code table from help.go")
	}
}

func TestPublishHelpShowsTheFlow(t *testing.T) {
	t.Parallel()

	code, out, _ := runCLI(t, "publish", "--help")
	if code != exitOK || !strings.Contains(out, "How publishing works:") ||
		!strings.Contains(out, "Example:") {
		t.Fatalf("exit %d: %s", code, out)
	}
}
