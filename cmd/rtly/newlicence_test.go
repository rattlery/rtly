package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/pack"
)

func TestNewTakesALicence(t *testing.T) {
	t.Chdir(t.TempDir())

	code, _, errText := runCLI(t, cmdNew, "github.com/acme/widgets", flagLicense, "not a licence")
	if code != exitRefused || !strings.Contains(errText, flagLicense) {
		t.Fatalf("%d %q", code, errText)
	}

	out := mustRun(t, cmdNew, "github.com/acme/widgets", flagLicense, "MIT")

	body, err := os.ReadFile(filepath.Join("widgets", pack.ManifestFile))
	if err != nil || !strings.Contains(string(body), `"MIT"`) ||
		!strings.Contains(out, "Chose licence MIT") {
		t.Fatalf("%v %s %q", err, body, out)
	}
}

func TestNewSaysAnEmptyLicenceWasIgnored(t *testing.T) {
	t.Chdir(t.TempDir())

	out := mustRun(t, cmdNew, "github.com/acme/widgets", flagLicense, "")
	if !strings.Contains(out, "--license is empty") {
		t.Errorf("%q", out)
	}
}

func TestAskLicenceKeepsAnEmptyAnswer(t *testing.T) {
	t.Parallel()

	if got := askLicence(strings.NewReader("\n"), io.Discard); got != "" {
		t.Errorf("got %q", got)
	}

	if got := askLicence(strings.NewReader(" ISC \n"), io.Discard); got != "ISC" {
		t.Errorf("got %q", got)
	}
}
