package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestDryRunSaysItProvedNothing(t *testing.T) { //nolint:paralleltest // t.Chdir
	dryProject(t)
	put(t, "rattlery.json", manifestText(t, anyName, anyVersion))
	put(t, "BUILD", "rattle_library(name = \"app\", srcs = [\"src/lib.rt\"])\n")
	put(t, "src/lib.rt", "x")

	for canPublish, want := range map[bool]string{true: "run: rtly claims", false: "rtly init --ci"} {
		var out bytes.Buffer

		deps := testEnv(&out)
		deps.canPublish = canPublish

		//nolint:errcheck // only what it says counts here
		_ = dryRun(t.Context(), deps,
			&publishOpts{bundle: nil, dir: ".", confirm: "", yes: false, inCI: false, dryRun: true})

		said := out.String()
		if !strings.Contains(said, "stated in the source\nThis dry run did not build or prove") ||
			!strings.Contains(said, want) || strings.Contains(said, "proved by the build") {
			t.Errorf("can publish %v: %q", canPublish, said)
		}
	}

	_, out, errOut := runCLI(t, cmdPublish, flagDryRun, flagJSON)
	for _, want := range []string{`"claims": `, `"built": false`, `"proved": false`, `"claims_note": "This dry run`} {
		if !strings.Contains(out, want) {
			t.Errorf("no %s in %q, err %q", want, out, errOut)
		}
	}
}
