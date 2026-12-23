package main

import (
	"strings"
	"testing"
)

func TestDryRunWarnsAboutAnEnsuresThatSaysNothing(t *testing.T) { //nolint:paralleltest // t.Chdir
	dryProject(t)
	put(t, "rattlery.json", manifestText(t, anyName, anyVersion))
	put(t, "MODULE.bazel", "module(name = \"low\")\n")
	put(t, "BUILD.bazel", "rattle_library(name = \"low\")\n")
	put(t, "src/lib.rt", "fn f(n: u64) -> u64 ensures { n <= 10 } { n }\n")

	_, out, errText := runCLI(t, cmdPublish, flagDryRun)
	if !strings.Contains(out, "Warning: low::f is proved, but no ensures mentions") {
		t.Fatalf("out %q, err %q", out, errText)
	}
}
