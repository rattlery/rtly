package main

import "testing"

func TestRunShowsTheWholeLineForAShortName(t *testing.T) { //nolint:paralleltest // t.Chdir
	_, ctx := installSetup(t, "")
	shortNamedHub(t, 200)

	has(t, rtlyIn(ctx, t, exitUsage, cmdRun, "lib", "--", "a b"),
		`Run: rtly run github.com/acme/lib -- "a b"`)
}
