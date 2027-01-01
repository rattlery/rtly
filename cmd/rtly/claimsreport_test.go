package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/goals"
)

func proving(ctx context.Context, t *testing.T, events, said string, failed error) context.Context {
	t.Helper()

	return context.WithValue(ctx, proverKey{}, claims.Runner(
		func(ctx context.Context, root string, args ...string) error {
			watch := claims.Watched(ctx)

			for _, flag := range watch.Flags {
				if path, found := strings.CutPrefix(flag, eventsFlag); found {
					put(t, path, events)
				}
			}

			put(t, filepath.Join(root, "bazel-bin", "mylib.verdict.axioms"), "")
			watch.Said(args, said)

			return failed
		}))
}

type claimsSaid struct {
	stdout, stderr string
}

func claimsHere(ctx context.Context, t *testing.T, args ...string) (claimsSaid, error) {
	t.Helper()

	var out, errText strings.Builder

	err := claimsCmd(ctx, env{
		stdin: strings.NewReader(""), stdout: &out, errlog: log.New(&errText, "", 0),
		progress: nil, client: nil, canPublish: true,
	}, args)

	return claimsSaid{stdout: out.String(), stderr: errText.String()}, err
}

//nolint:paralleltest // provedSetup sets the environment
func TestClaimsReportKeepsStdoutToTheClaims(t *testing.T) {
	ctx := proving(provedSetup(t), t, builtEvent("//:mylib"), "INFO: done\n", nil)

	said, err := claimsHere(ctx, t, flagReport, flagJSON, "mylib")
	if err != nil || !json.Valid([]byte(said.stdout)) ||
		!strings.Contains(said.stderr, "Wrote the proof report") {
		t.Fatal(err, said)
	}

	report, err := fs.ReadFile(os.DirFS("mylib"), ".rtly/report/report.json")
	if err != nil || !strings.Contains(string(report), "//:mylib") {
		t.Error(err, string(report))
	}
}

//nolint:paralleltest // provedSetup sets the environment
func TestClaimsReportIsWrittenWhenTheProofFails(t *testing.T) {
	ctx := proving(provedSetup(t), t, "", refusedBuild, claims.ErrBuild)

	_, err := claimsHere(ctx, t, flagReport, "mylib")
	if !errors.Is(err, claims.ErrBuild) {
		t.Fatal(err)
	}

	report, err := fs.ReadFile(os.DirFS("mylib"), ".rtly/report/report.md")
	if err != nil || !strings.Contains(string(report), "goal in") {
		t.Error(err, string(report))
	}

	for _, name := range []string{"report.md", "report.json", "report.sarif"} {
		report, err = fs.ReadFile(os.DirFS("mylib"), ".rtly/report/"+name)
		if err != nil || strings.Contains(string(report), "did not finish") {
			t.Error(err, string(report))
		}
	}
}

type killed struct{ error }

func (killed) ExitCode() int { return 37 }

func (k killed) Unwrap() error { return k.error }

//nolint:paralleltest // provedSetup sets the environment
func TestClaimsReportSaysThatBazelCutTheProofOff(t *testing.T) {
	ctx := proving(provedSetup(t), t, "", refusedBuild, killed{claims.ErrBuild})

	_, err := claimsHere(ctx, t, flagReport, "mylib")
	if !errors.Is(err, claims.ErrBuild) {
		t.Fatal(err)
	}

	sarif := read(t, "mylib/.rtly/report/report.sarif")
	if !strings.Contains(sarif, "did not finish") {
		t.Error(sarif)
	}
}

// placedAt wants the SARIF result about a target left out at a line of the BUILD file.
func placedAt(t *testing.T, target string, line int) {
	t.Helper()

	body, err := fs.ReadFile(os.DirFS("mylib"), ".rtly/report/report.sarif")
	if err != nil {
		t.Fatal(err)
	}

	has(t, string(body), "Not checked: "+target)
	has(t, string(body), `"uri": "BUILD.bazel"`)
	has(t, string(body), fmt.Sprintf(`"startLine": %d`, line))
}

//nolint:paralleltest // provedSetup sets the environment
func TestClaimsReportOfAnEarlierRunDoesNotStay(t *testing.T) {
	ctx := provedSetup(t)
	old := filepath.Join("mylib", ".rtly", "report", "report.md")
	put(t, old, "earlier")

	stopped := context.WithValue(ctx, proverKey{}, claims.Runner(
		func(context.Context, string, ...string) error { return claims.ErrBuild }))

	_, err := claimsHere(stopped, t, flagReport, "mylib")
	if !errors.Is(err, claims.ErrBuild) {
		t.Fatal(err)
	}

	_, err = os.Stat(old)
	if !os.IsNotExist(err) {
		t.Error("the earlier report is still there", err)
	}
}

func querying(ctx context.Context, t *testing.T, rules ...string) context.Context {
	t.Helper()

	fake := fakeOf(ctx, t)
	fake.query = func(context.Context, string, ...string) ([]byte, error) {
		return []byte(strings.Join(rules, "\n")), nil
	}

	return context.WithValue(ctx, builderKey{}, fake)
}

func rule(name string, proved bool) string {
	return fmt.Sprintf(`{"rule":{"name":%q,"attribute":[{"name":"proved","booleanValue":%t}]}}`,
		name, proved)
}

// reportSays wants each part in report.md, and a report.json that is not complete.
func reportSays(t *testing.T, parts ...string) {
	t.Helper()

	dir := os.DirFS(filepath.Join("mylib", ".rtly", "report"))
	text, err := fs.ReadFile(dir, "report.md")

	data, again := fs.ReadFile(dir, "report.json")
	if err != nil || again != nil {
		t.Fatal(err, again)
	}

	for _, part := range parts {
		has(t, string(text), part)
	}

	if strings.Contains(string(text), ": checked.") ||
		!strings.Contains(string(data), `"complete": false`) {
		t.Error(string(text), string(data))
	}
}

//nolint:paralleltest // provedSetup sets the environment
func TestClaimsReportNamesWhatItLeftUnchecked(t *testing.T) {
	setup := provedSetup(t)
	setup = querying(setup, t, rule("//:mylib", true), rule("//:tool", true))

	_, err := claimsHere(proving(setup, t, builtEvent("//:mylib"), "INFO: done\n", nil), t,
		flagReport, "mylib")
	if err != nil {
		t.Fatal(err)
	}

	reportSays(t, "not everything was checked", "## Not checked",
		"//:tool (Bazel did not build it)")
}

//nolint:paralleltest // provedSetup sets the environment
func TestClaimsReportAndCheckReportSayNothingWasChecked(t *testing.T) {
	setup := provedSetup(t)
	built := builtEvent("//:mylib")

	for _, one := range []struct {
		says  string
		rules []string
	}{
		{says: "//:mylib (proved = False)", rules: []string{rule("//:mylib", false)}},
		{says: "no Rattle library or program", rules: nil},
	} {
		asked := querying(setup, t, one.rules...)

		_, err := claimsHere(proving(asked, t, built, "INFO: done\n", nil), t, flagReport, "mylib")
		if err != nil {
			t.Fatal(err)
		}

		reportSays(t, nothingChecked, one.says)

		var argv []string

		rtlyIn(fakeTester(asked, exitOK, built+"\nINFO: done\n", &argv), t, exitRefused,
			cmdCheck, flagReport, "mylib")
		reportSays(t, nothingChecked, one.says)
	}
}

func TestClaimsReportSaysThereIsNoRattleLibrary(t *testing.T) {
	setup := provedSetup(t)
	setup = querying(setup, t, rule("//:tool", true))
	put(t, filepath.Join("mylib", "BUILD.bazel"), "# a program\nrattle_binary(name = \"tool\")\n")

	err := os.RemoveAll(filepath.Join("mylib", "src"))
	if err != nil {
		t.Fatal(err)
	}

	said, err := claimsHere(proving(setup, t, "", "", nil), t, flagReport, "mylib")
	if err == nil || !noLibrary(err) {
		t.Fatal(err, said.stderr)
	}

	has(t, said.stderr, "Wrote the proof report: .rtly/report/report.md")
	reportSays(t, "there is no rattle_library here", "//:tool (Bazel did not build it)")
	placedAt(t, "//:tool (Bazel did not build it)", 2)

	// Without the fake, claims takes this for a project with nothing to build, and asks antt.
	tools := t.TempDir()
	for _, name := range []string{"antt", "antt.exe"} {
		//nolint:gosec // it has to be found as a program
		err = os.WriteFile(filepath.Join(tools, name), []byte("antt"), 0o755)
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("PATH", tools)

	said, err = claimsHere(setup, t, flagReport, "mylib")
	if err != nil {
		t.Fatal(err, said.stderr)
	}

	has(t, said.stderr, "Wrote the proof report: .rtly/report/report.md")
	reportSays(t, "there is no rattle_library here", "//:tool (Bazel did not build it)")
}

//nolint:paralleltest // provedSetup sets the environment
func TestCheckJSONIsCompleteOnlyAsTheReportIs(t *testing.T) {
	setup := provedSetup(t)
	asked := querying(setup, t, rule("//:mylib", true), rule("//:off", false))

	var argv []string

	got := goalReport(
		fakeTester(asked, exitOK, builtEvent("//:mylib")+"\nINFO: done\n", &argv), t, exitRefused,
		cmdCheck, flagJSON, "mylib")
	if got.Complete || len(got.Left) != 1 {
		t.Error(got)
	}

	kept, _, found := goals.Last("mylib")
	if !found || !kept.Complete {
		t.Error("the kept run no longer says that it finished", found, kept)
	}

	got.Finished()

	if !got.Complete || got.Printed().Complete {
		t.Error("reading it back does not give the run that finished", got)
	}
}
