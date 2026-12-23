package main

import (
	"bytes"
	"strings"
	"testing"
)

//nolint:paralleltest // t.Chdir
func TestDryRunWhereNothingCanBePublishedNamesCIOnly(t *testing.T) {
	dryProject(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("RATTLE_HOME", "")
	put(t, "rattlery.json", manifestText(t, anyName, anyVersion))
	put(t, "MODULE.bazel",
		"module(name = \"lib\", version = \"1.0.0\")\nbazel_dep(name = \"rattle\")\n")

	var out bytes.Buffer

	//nolint:errcheck // only what it says counts here
	_ = dryRun(t.Context(), testEnv(&out),
		&publishOpts{bundle: nil, dir: ".", yes: false, inCI: false, dryRun: true})

	if said := out.String(); !strings.Contains(said, "rtly init --ci") ||
		strings.Contains(said, "toolchain install") {
		t.Errorf("out %q", said)
	}
}
