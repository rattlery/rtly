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
		!strings.Contains(out, "Chose licence MIT") ||
		!strings.Contains(out, "add a LICENSE file yourself") {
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

func TestOnlyAPersonAtATerminalIsAsked(t *testing.T) {
	t.Parallel()

	//nolint:exhaustruct_v5 // streams only
	deps := env{stdin: strings.NewReader(""), stdout: io.Discard}
	terminal := func(any) bool { return true }
	pipe := func(stream any) bool { return stream == deps.stdout }
	bare := func(string) string { return "" }
	ci := func(name string) string { return map[string]string{"CI": "true"}[name] }

	if !mayAsk(deps, bare, terminal) || mayAsk(deps, ci, terminal) || mayAsk(deps, bare, pipe) {
		t.Error("asks at a terminal outside CI only")
	}

	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = null.Close() }) //nolint:errcheck // only read

	if atTerminal(null) {
		t.Error("the null device is not a terminal")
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
