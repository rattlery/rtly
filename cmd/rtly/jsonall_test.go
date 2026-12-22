package main

import (
	"strings"
	"testing"
)

func TestFetchAndRemoveTakeJSON(t *testing.T) { //nolint:paralleltest // t.Chdir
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
