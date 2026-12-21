package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/core/recheck"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

type fakeRunner struct {
	err      error
	statuses []recheck.Status
}

func (f fakeRunner) Run(context.Context, string) ([]recheck.Status, error) {
	return f.statuses, f.err
}

var errBoom = errors.New("boom")

const recheckClaims = `{"properties":[{"name":"sorted","status":"proved"},{"name":"fast","status":"assumed"}]}`

func recheckHub(t *testing.T, result string, proved int) *fetchtest.Hub {
	t.Helper()

	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Time{}, Claims: recheckClaims, Data: fetchtest.Tar(t)},
	})

	if result != "" {
		hub.AddRecheck(t, libName, ver100, fmt.Sprintf(
			`{"kind":"recheck","name":"acme/lib","version":"1.0.0","sha256":%q,"checker":"k",`+
				`"result":%q,"compiler_hash":"c","toolchain_hash":"t","verdict_sha256":"v",`+
				`"proved":%d,"total":2,"differs":0,"time":"2026-12-21T00:00:00Z"}`,
			hub.Sum, result, proved,
		))
	}

	return hub
}

func recheckRun(t *testing.T, hub *fetchtest.Hub, runner recheck.Runner) (string, error) {
	t.Helper()
	t.Chdir(t.TempDir())

	var out bytes.Buffer

	spec, err := fetch.ParseSpec(libName + "@" + ver100)
	if err != nil {
		t.Fatal(err)
	}

	err = runRecheck(context.Background(), &out, hub.Client(), runner, spec)

	return out.String(), err
}

func reproducing(names ...string) fakeRunner {
	runner := fakeRunner{err: nil, statuses: nil}
	for _, name := range names {
		runner.statuses = append(runner.statuses, recheck.Status{Name: name, Status: "admitted"})
	}

	return runner
}

func TestRecheckMatchesRattlerysVerdict(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := recheckRun(t, recheckHub(t, "match", 1), reproducing("sorted"))
	if err != nil {
		t.Fatal(err, out)
	}

	for _, want := range []string{
		"sorted: claimed proved, reproduced proved",
		"fast: claimed assumed, reproduced not proved",
		"matches Rattlery's verdict",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
}

func TestRecheckFailsWhenAClaimDoesNotReproduce(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := recheckRun(t, recheckHub(t, "differs", 1), reproducing("fast"))
	if !errors.Is(err, fetch.ErrRefused) ||
		!strings.Contains(out, "sorted: claimed proved, reproduced not proved") ||
		!strings.Contains(out, "matches Rattlery's verdict") {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestRecheckFailsWhenTheVerdictDiffers(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := recheckRun(t, recheckHub(t, "differs", 0), reproducing("sorted", "fast"))
	if !errors.Is(err, fetch.ErrRefused) ||
		!strings.Contains(out, "differs from Rattlery's verdict") {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestRecheckWithoutAVerdict(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := recheckRun(t, recheckHub(t, "", 0), reproducing("sorted"))
	if err != nil || !strings.Contains(out, "no verdict from Rattlery yet") {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestRecheckRefusesAVerdictWithABadSignature(t *testing.T) { //nolint:paralleltest // t.Chdir
	hub := recheckHub(t, "match", 1)
	hub.Mutate = func(path string, body []byte) []byte {
		if strings.HasPrefix(path, "/log/entries/") &&
			bytes.Contains(body, []byte(`"kind":"recheck"`)) {
			return bytes.Replace(body, []byte(`"result":"match"`), []byte(`"result":"differs"`), 1)
		}

		return body
	}

	out, err := recheckRun(t, hub, reproducing("sorted"))
	if !errors.Is(err, fetch.ErrVerify) || strings.Contains(out, "Rattlery's verdict") {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestRecheckReportsAToolchainFailure(t *testing.T) { //nolint:paralleltest // t.Chdir
	_, err := recheckRun(t, recheckHub(t, "", 0), fakeRunner{err: errBoom, statuses: nil})
	if !errors.Is(err, fetch.ErrRefused) || !strings.Contains(err.Error(), "boom") {
		t.Fatal(err)
	}
}

func TestRecheckNeedsAVersion(t *testing.T) {
	t.Parallel()

	code, _, errText := runCLI(t, cmdRecheck, libName)
	if code != exitUsage || !strings.Contains(errText, "rtly recheck") {
		t.Fatalf("%d %q", code, errText)
	}
}
