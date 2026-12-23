package main

import (
	"os"
	"strings"
	"testing"
)

const nullJSON = "null"

func claimsInputs(t *testing.T) {
	t.Helper()
	t.Setenv("RTLY_HUB", "http://127.0.0.1:1")
	t.Chdir(t.TempDir())

	for name, text := range map[string]string{
		"base.json":  `{"properties":[{"name":"a","status":"proved"}],"unproved_modules":null}`,
		"head.json":  `{"properties":[{"name":"a","status":"assumed"}]}`,
		"cut.json":   `{"properties":[`,
		"other.json": `{}`,
		"null.json":  nullJSON,
		"huge.json":  `{"properties":[]}` + strings.Repeat(" ", 16<<20),
	} {
		err := os.WriteFile(name, []byte(text), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}
}

//nolint:paralleltest // claimsInputs changes the folder and environment
func TestDiffClaimsRefusesBadFiles(t *testing.T) {
	claimsInputs(t)

	for _, bad := range []string{"cut.json", "other.json", "null.json", "huge.json", "none.json", "."} {
		code, out, errText := runCLI(t, cmdDiff, flagClaims, "base.json", bad)
		if code != exitRefused || out != "" || strings.Count(errText, "\n") != 1 {
			t.Errorf("%s: %d %q %q", bad, code, out, errText)
		}
	}
}

//nolint:paralleltest // claimsInputs changes the folder and environment
func TestDiffClaimsFiles(t *testing.T) {
	claimsInputs(t)

	code, out, errText := runCLI(t, cmdDiff, flagClaims, "base.json", "head.json", flagJSON)

	if code != exitOK || !strings.Contains(out, `"weaker": 1`) || strings.Contains(out, "package") {
		t.Fatalf("%d %q %q", code, out, errText)
	}

	code, out, _ = runCLI(t, cmdDiff, flagClaims, "base.json", "head.json")
	if code != exitOK || !strings.Contains(out, "! a: proved before, now assumed") {
		t.Fatalf("%d %q", code, out)
	}

	code, _, errText = runCLI(t, cmdDiff, flagClaims, "base.json", "head.json", "head.json")
	if code != exitUsage || errText == "" {
		t.Errorf("%d %q", code, errText)
	}
}
