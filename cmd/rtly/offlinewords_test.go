package main

import (
	"strings"
	"testing"
)

func TestOfflineUpdateSaysOnlyWhatIsSaved(t *testing.T) { //nolint:paralleltest // t.Chdir
	twoVersions(t)
	mustRun(t, cmdAdd, libName+"@0.4.0")

	for _, args := range [][]string{{cmdUpdate, flagOffline}, {cmdUpdate, flagOffline, flagDryRun}} {
		t.Setenv("RTLY_OFFLINE", "")

		out := mustRun(t, args...)
		if strings.Contains(out, "Up to date") ||
			!strings.Contains(out, "Nothing newer in what is saved here.") {
			t.Fatal(args, out)
		}
	}
}

func TestWhyEndsItsSentence(t *testing.T) { //nolint:paralleltest // t.Chdir
	twoVersions(t)
	mustRun(t, cmdAdd, libName+"@0.4.0")

	for _, word := range []string{"github.com/acme/nothere", "zzzzzzzz"} {
		_, _, errText := runCLI(t, cmdWhy, word)
		if !strings.Contains(errText, "is not in rtly.lock: run rtly tree to see what is locked") {
			t.Fatal(word, errText)
		}
	}
}
