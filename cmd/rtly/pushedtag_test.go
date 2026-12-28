package main

import (
	"strings"
	"testing"
)

func TestTaggedStepSaysWhatHelpsOnceTheTagIsPushed(t *testing.T) { //nolint:paralleltest // t.Chdir
	_, out, deps := bumpProject(t, nextPatch, "")
	put(t, ".github/workflows/rattlery.yml", writtenCI)
	git(t, "init", "-q")
	tagged("v" + nextPatch)(t)

	sayNext(t.Context(), deps, project{dir: ".", name: libName, version: nextPatch, written: true})

	if !strings.Contains(out.String(), "if the tag is there already, run its CI job again") {
		t.Errorf("next = %q", out.String())
	}
}
