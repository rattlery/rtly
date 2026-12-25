package main

import (
	"context"
	"os"
	"testing"
)

const ownApp = "myapp"

func TestRunTakesAFolderThatReadsLikeAName(t *testing.T) {
	_, ctx := installSetup(t, "")
	ran := false
	ctx = context.WithValue(ctx, launchKey{}, func(string, []string, []string) error {
		ran = true

		return nil
	})

	err := os.Mkdir("examples", 0o750)
	if err != nil {
		t.Fatal(err)
	}

	t.Chdir("examples")
	rtlyIn(ctx, t, exitOK, cmdNew, ownApp, flagBin)
	t.Chdir("..")

	out := rtlyIn(labelled(ctx, t, nil, "//:"+ownApp), t, exitOK, cmdRun, "examples/"+ownApp)
	if !ran {
		t.Fatal(out)
	}
}
