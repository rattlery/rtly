package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/core/envrun"
)

func TestTestThatDidNotBuild(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	test := envrun.Test{
		Label:    "//:a_test",
		Runfiles: filepath.Join(dir, "a_test.runfiles"),
		Exe:      "a_test",
	}

	if !withoutRunfiles(test) {
		t.Fatal("no runfiles at all")
	}

	put(t, filepath.Join(test.Runfiles, "_main", "a_test"), "#!/bin/sh\n")

	if withoutRunfiles(test) {
		t.Fatal("built")
	}

	err := os.Symlink(
		filepath.Join(dir, "never_built"),
		filepath.Join(test.Runfiles, "_main", "data"),
	)
	if err != nil {
		t.Skip(err)
	}

	if !withoutRunfiles(test) {
		t.Fatal("a link that leads nowhere")
	}
}
