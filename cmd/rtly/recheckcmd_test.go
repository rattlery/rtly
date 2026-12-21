package main

import (
	"bytes"
	"context"
	"errors"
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

func verdictLine(t *testing.T, hub *fetchtest.Hub, sorted, fast bool) []byte {
	t.Helper()

	verdict := recheck.Verdict{
		Kind:          "recheck",
		Name:          libName,
		Version:       ver100,
		SHA256:        "sha256:" + hub.Sum,
		CompilerHash:  "sha256:" + strings.Repeat("a", 64),
		ToolchainHash: "sha256:" + strings.Repeat("b", 64),
		Time:          "2026-12-21T00:00:00Z",
		Method:        1,
		Properties: []recheck.Property{
			{Name: "sorted", Proved: sorted},
			{Name: "fast", Proved: fast},
		},
	}

	line, err := verdict.Encode()
	if err != nil {
		t.Fatal(err)
	}

	return line
}

func recheckHub(t *testing.T, verdict []bool) *fetchtest.Hub {
	t.Helper()

	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Time{}, Claims: recheckClaims, Data: fetchtest.Tar(t)},
	})

	if verdict != nil {
		hub.AddRecheck(t, libName, ver100, verdictLine(t, hub, verdict[0], verdict[1]))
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
	out, err := recheckRun(t, recheckHub(t, []bool{true, false}), reproducing("sorted"))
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

func TestRecheckNamesTheDifferingProperty(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := recheckRun(t, recheckHub(t, []bool{true, true}), reproducing("sorted"))
	if !errors.Is(err, fetch.ErrRefused) ||
		!strings.Contains(out, "fast: Rattlery has proved, this check has not proved") ||
		strings.Contains(out, "sorted: Rattlery") {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestRecheckFailsWhenAClaimDoesNotReproduce(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := recheckRun(t, recheckHub(t, []bool{false, true}), reproducing("fast"))
	if !errors.Is(err, fetch.ErrRefused) ||
		!strings.Contains(out, "sorted: claimed proved, reproduced not proved") ||
		!strings.Contains(out, "matches Rattlery's verdict") {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestRecheckWithoutAVerdict(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := recheckRun(t, recheckHub(t, nil), reproducing("sorted"))
	if err != nil || !strings.Contains(out, "no verdict from Rattlery yet") {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestRecheckRefusesATamperedVerdict(t *testing.T) { //nolint:paralleltest // t.Chdir
	hub := recheckHub(t, []bool{true, false})
	hub.Mutate = func(path string, body []byte) []byte {
		if strings.HasSuffix(path, "/recheck") {
			return bytes.Replace(body, []byte("sorted"), []byte("sortee"), 1)
		}

		return body
	}

	out, err := recheckRun(t, hub, reproducing("sorted"))
	if !errors.Is(err, fetch.ErrVerify) || strings.Contains(out, "Rattlery's verdict") {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestRecheckRefusesTamperedClaims(t *testing.T) { //nolint:paralleltest // t.Chdir
	hub := recheckHub(t, []bool{true, false})
	hub.Mutate = func(path string, body []byte) []byte {
		if strings.HasPrefix(path, "/a/") && bytes.Contains(body, []byte("sorted")) {
			return bytes.Replace(body, []byte("proved"), []byte("assumed"), 1)
		}

		return body
	}

	_, err := recheckRun(t, hub, reproducing("sorted"))
	if !errors.Is(err, fetch.ErrVerify) {
		t.Fatal(err)
	}
}

func TestRecheckSaysWhenClaimsAreMissing(t *testing.T) { //nolint:paralleltest // t.Chdir
	hub := recheckHub(t, []bool{true, false})
	hub.DropClaims(libName, ver100)

	_, err := recheckRun(t, hub, reproducing("sorted"))
	if !errors.Is(err, fetch.ErrRefused) ||
		!strings.Contains(err.Error(), "claims cannot be checked") {
		t.Fatal(err)
	}
}

func TestRecheckReportsAToolchainFailure(t *testing.T) { //nolint:paralleltest // t.Chdir
	_, err := recheckRun(
		t,
		recheckHub(t, nil),
		fakeRunner{err: errBoom, statuses: nil},
	)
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
