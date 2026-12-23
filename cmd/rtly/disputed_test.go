package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const disputedNote = `{"versions":[{"version":"1.0.0","disputed":"wrong claim"},` +
	`{"version":"1.1.0","disputed":"wrong claim"}]}`

func TestRefuseDisputedInAddUpdateFetchAndVerify(t *testing.T) { //nolint:paralleltest // t.Chdir
	release := func(source string) fetchtest.Release {
		return fetchtest.Release{
			Time:   time.Time{},
			Claims: provedClaims,
			Data:   fetchtest.TarWith(t, source),
		}
	}
	served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: release("module a\n"), ver110: release("module b\n"),
	})
	served.AddPackage(t, "acme", "leaf", map[string][]byte{ver100: fetchtest.Tar(t)})
	runHub(t, served)

	mustRun(t, cmdAdd, lib100, leafName)

	served.Package = disputedNote

	mustRun(t, cmdFetch)
	writeFile(t, "rtly.toml", "refuse_disputed = true\n")

	refused := func(installed string, args ...string) {
		t.Helper()

		code, out, errText := runCLI(t, args...)
		if code != exitRefused ||
			!strings.Contains(out+errText, installed+" is disputed: wrong claim") {
			t.Errorf("%v: %d %q %q", args, code, out, errText)
		}
	}

	refused(lib100, cmdAdd, lib100)
	refused(libName+"@"+ver110, cmdUpdate, libName)
	refused(leafName+"@"+ver100, cmdFetch)
	refused(leafName+"@"+ver100, cmdVerify)

	// A fetch of one missing package still looks at those already installed.
	err := os.RemoveAll(".rtly/pkgs/acme/lib")
	if err != nil {
		t.Fatal(err)
	}

	refused(leafName+"@"+ver100, cmdFetch)
}
