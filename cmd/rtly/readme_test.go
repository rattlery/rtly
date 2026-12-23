package main

import (
	"fmt"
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

	for _, kind := range exitKinds() {
		if kind.name != "" &&
			!strings.Contains(string(readme), fmt.Sprintf("%#q (%d)", kind.name, kind.code)) {
			t.Errorf("docs/usage.md does not name %s as %d", kind.name, kind.code)
		}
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
