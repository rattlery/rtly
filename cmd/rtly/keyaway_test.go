package main

import (
	"slices"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestAnAddOfSeveralAsksForAKeyListOnce(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := signedHub(t, fetchtest.Tar(t))
	served.AddPackage(t, "acme", "lib", map[string][]byte{ver100: fetchtest.Tar(t)})
	served.AddPackage(t, "acme", "doc", map[string][]byte{ver100: fetchtest.Tar(t)})
	runHub(t, served)
	writeFile(t, "MODULE.bazel", appModule)

	code, out, errText := runCLI(
		t, cmdAdd, "github.com/acme/app", "github.com/acme/lib", "github.com/acme/doc",
	)
	if code != exitOK {
		t.Fatal(out, errText)
	}

	if asked := served.KeyAsks(); !slices.Equal(asked, []string{"github.com/acme"}) {
		t.Errorf("asked for %v", asked)
	}
}
