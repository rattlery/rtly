package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/core/recheck"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

type fakeRunner struct {
	err      error
	statuses []recheck.Status
}

func (f fakeRunner) prove(context.Context, string) ([]libraryRun, error) {
	return []libraryRun{
		{name: "", outcome: held, statuses: f.statuses, why: nil, tests: nil},
	}, f.err
}

var errBoom = errors.New("boom")

const (
	compilerHash = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	localHash    = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

const recheckClaims = `{"compiler_hash":"` + compilerHash + `",` +
	`"properties":[{"name":"sorted","status":"proved"},{"name":"fast","status":"assumed"}]}`

func verdictLine(t *testing.T, hub *fetchtest.Hub, props ...recheck.Property) []byte {
	t.Helper()

	verdict := recheck.Verdict{
		Kind:          "recheck",
		Name:          libName,
		Version:       ver100,
		SHA256:        "sha256:" + hub.Sum,
		CompilerHash:  localHash,
		ToolchainHash: "sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
		Time:          "2026-12-21T00:00:00Z",
		Method:        1,
		Properties:    props,
	}

	line, err := verdict.Encode()
	if err != nil {
		t.Fatal(err)
	}

	return line
}

func propsOf(sorted, fast bool) []recheck.Property {
	return []recheck.Property{{Name: "sorted", Proved: sorted}, {Name: "fast", Proved: fast}}
}

func recheckHub(t *testing.T, verdicts ...[]recheck.Property) *fetchtest.Hub {
	t.Helper()

	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Time{}, Claims: recheckClaims, Data: fetchtest.Tar(t)},
	})

	for _, props := range verdicts {
		hub.AddRecheck(t, libName, ver100, verdictLine(t, hub, props...))
	}

	return hub
}

func picked(runner prover, local string) picker {
	return func(string, claims.Options) (prover, string, error) {
		return runner, local, nil
	}
}

func TestRecheckTakesRepoNamesByTheLogPosition(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, position := range []int{
		fetch.NamesFrom - 1, fetch.NamesFrom, fetch.RepoRulesFrom - 1, fetch.RepoRulesFrom,
	} {
		hub := fetchtest.NewWith(t, "acme", "lib", nil)
		hub.PadTo(t, position)
		hub.AddReleases(t, libName, map[string]fetchtest.Release{
			ver100: {Time: time.Time{}, Claims: recheckClaims, Data: fetchtest.Tar(t)},
		})
		t.Chdir(t.TempDir())

		spec, err := fetch.ParseSpec(libName + "@" + ver100)
		if err != nil {
			t.Fatal(err)
		}

		var got claims.Options

		pick := func(
			_ string, opts claims.Options,
		) (prover, string, error) {
			got = opts

			return reproducing("sorted"), localHash, nil
		}

		err = runRecheck(context.Background(), &bytes.Buffer{}, hub.Client(), pick, spec)
		if got.StatedNames != (position >= fetch.NamesFrom) ||
			got.RepoRules != (position >= fetch.RepoRulesFrom) {
			t.Error(position, got, err)
		}
	}
}

func recheckRun(t *testing.T, hub *fetchtest.Hub, runner prover) (string, error) {
	t.Helper()
	t.Chdir(t.TempDir())

	var out bytes.Buffer

	spec, err := fetch.ParseSpec(libName + "@" + ver100)
	if err != nil {
		t.Fatal(err)
	}

	err = runRecheck(context.Background(), &out, hub.Client(), picked(runner, localHash), spec)

	return out.String(), err
}

func reproducing(names ...string) fakeRunner {
	runner := fakeRunner{err: nil, statuses: nil}
	for _, name := range names {
		runner.statuses = append(runner.statuses, recheck.Status{
			Name: name, Status: "admitted", Says: "", Scope: "", Covers: "", Statement: "",
		})
	}

	return runner
}

func TestRecheckMatchesRattlerysVerdict(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := recheckRun(t, recheckHub(t, propsOf(true, false)), reproducing("sorted"))
	if err != nil {
		t.Fatal(err, out)
	}

	for _, want := range []string{
		"sorted: claimed proved, reproduced proved",
		"fast: claimed assumed, reproduced not proved",
		"matches Rattlery's verdict",
		"compiler: this machine " + localHash + ", Rattlery " + localHash + ", publisher " + compilerHash,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
}

func TestRecheckNamesTheDifferingProperty(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := recheckRun(t, recheckHub(t, propsOf(true, true)), reproducing("sorted"))
	if !errors.Is(err, fetch.ErrRefused) ||
		!strings.Contains(out, "fast: Rattlery has proved, this check has not proved") ||
		strings.Contains(out, "sorted: Rattlery") {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestRecheckFailsWhenAClaimDoesNotReproduce(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := recheckRun(t, recheckHub(t, propsOf(false, true)), reproducing("fast"))
	if !errors.Is(err, fetch.ErrRefused) ||
		!strings.Contains(out, "sorted: claimed proved, reproduced not proved") ||
		!strings.Contains(out, "a claimed proof did not reproduce here: sorted") ||
		!strings.Contains(
			out,
			"Rattlery's verdict says a claimed proof did not reproduce: sorted",
		) ||
		strings.Contains(out, "matches Rattlery's verdict") ||
		!strings.Contains(out, "Rattlery's verdict says the same of every claim") {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestRecheckWithoutAVerdict(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := recheckRun(t, recheckHub(t), reproducing("sorted"))
	if err != nil || !strings.Contains(out, "the log has no re-check of this version yet") {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestRecheckRefusesATamperedVerdict(t *testing.T) { //nolint:paralleltest // t.Chdir
	hub := recheckHub(t, propsOf(true, false))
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
	hub := recheckHub(t, propsOf(true, false))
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
	hub := recheckHub(t, propsOf(true, false))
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
		recheckHub(t),
		fakeRunner{err: errBoom, statuses: nil},
	)
	if !errors.Is(err, errCannotRun) || finish(cmdRecheck, err, exitRefused) != exitCannotRun ||
		!strings.Contains(err.Error(), "boom") {
		t.Fatal(err)
	}
}

func TestRecheckNeedsAPackageName(t *testing.T) {
	t.Parallel()

	code, _, errText := runCLI(t, cmdRecheck, "lib")
	if code != exitUsage || !strings.Contains(errText, "rtly recheck") {
		t.Fatalf("%d %q", code, errText)
	}
}

func TestRecheckWarnsBeforeRunning(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := recheckRun(t, recheckHub(t, propsOf(true, false)), reproducing("sorted"))
	if err != nil || !strings.Contains(out, "not sandboxed") {
		t.Fatal(err, out)
	}
}

func TestRecheckUsesTheNewestLoggedVerdict(t *testing.T) { //nolint:paralleltest // t.Chdir
	hub := recheckHub(t, propsOf(false, false), propsOf(true, false))

	out, err := recheckRun(t, hub, reproducing("sorted"))
	if err != nil || !strings.Contains(out, "matches Rattlery's verdict") {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestRecheckRefusesAnOlderVerdict(t *testing.T) { //nolint:paralleltest // t.Chdir
	hub := recheckHub(t, propsOf(false, false), propsOf(true, false))
	hub.SetVerdict(libName, ver100, verdictLine(t, hub, propsOf(false, false)...))

	_, err := recheckRun(t, hub, reproducing("sorted"))
	if !errors.Is(err, fetch.ErrVerify) {
		t.Fatal(err)
	}
}

func TestRecheckRefusesAHiddenVerdict(t *testing.T) { //nolint:paralleltest // t.Chdir
	hub := recheckHub(t, propsOf(true, false))
	hub.HideVerdict(libName, ver100)

	_, err := recheckRun(t, hub, reproducing("sorted"))
	if !errors.Is(err, fetch.ErrVerify) || !strings.Contains(err.Error(), "serves no verdict") {
		t.Fatal(err)
	}
}

func TestRecheckNamesAMissingProperty(t *testing.T) { //nolint:paralleltest // t.Chdir
	hub := recheckHub(t, []recheck.Property{{Name: "sorted", Proved: true}})

	out, err := recheckRun(t, hub, reproducing("sorted"))
	if !errors.Is(err, fetch.ErrRefused) ||
		!strings.Contains(out, "fast: missing from Rattlery's verdict") {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestRecheckSaysWhenTheCompilerDiffers(t *testing.T) {
	t.Chdir(t.TempDir())

	hub := recheckHub(t, propsOf(true, false))

	spec, err := fetch.ParseSpec(libName + "@" + ver100)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer

	other := "sha256:" + strings.Repeat("c", 64)

	pick := picked(reproducing("sorted"), other)

	err = runRecheck(context.Background(), &out, hub.Client(), pick, spec)
	if err != nil || !strings.Contains(out.String(), "not comparable one to one") ||
		!strings.Contains(out.String(), "compiler: this machine "+other+", Rattlery "+localHash+
			", publisher "+compilerHash) {
		t.Fatalf("%v: %q", err, out.String())
	}
}
