package main

import (
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/pack"
)

func TestAFailedAddOfSeveralNamesLeavesTheManifest(t *testing.T) { //nolint:paralleltest // t.Chdir
	runHub(t, signedHub(t, fetchtest.Tar(t)))
	writeFile(t, "MODULE.bazel", appModule)
	put(t, pack.ManifestFile, manifestText(t, anyName, anyVersion))

	before := projectState(t)
	code, out, errText := runCLI(t, cmdAdd, "github.com/acme/app", "github.com/acme/nosuch")

	has(t, out, "Nothing was added.")

	if after := projectState(t); code == exitOK || after != before {
		t.Fatal(errText, before, after)
	}
}
