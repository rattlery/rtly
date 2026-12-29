package main

import (
	"strings"
	"testing"
)

func TestNewAndInitRecommendTheExtension(t *testing.T) {
	t.Chdir(t.TempDir())

	said := mustRun(t, cmdNew, "myapp")
	has(t, said, editorFile)

	got := readText(t, "myapp/.vscode/extensions.json")
	if !strings.Contains(got, `"rattlery.rattlery"`) {
		t.Fatalf("new wrote %q", got)
	}
}

func TestInitLeavesAnExtensionsFileAlone(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	out := new(strings.Builder)
	deps := env{stdout: out} //nolint:exhaustruct_v5 // only the output is used

	recommendEditor(deps, dir)
	has(t, out.String(), "Wrote "+editorFile)

	writeFile(t, dir+"/"+editorFile, "{}\n")
	out.Reset()
	recommendEditor(deps, dir)

	if got := readText(t, dir+"/"+editorFile); got != "{}\n" || out.Len() != 0 {
		t.Fatalf("the file became %q and it said %q", got, out.String())
	}
}
