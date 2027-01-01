package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/goals"
)

func goalReport(ctx context.Context, t *testing.T, want int, args ...string) goals.Report {
	t.Helper()

	var out, said strings.Builder

	code := run(ctx, args, strings.NewReader(""), &out, &said)
	if code != want {
		t.Fatal(code, out.String(), said.String())
	}

	var got goals.Report

	err := json.Unmarshal([]byte(out.String()), &got) //nolint:musttag // rtly reads its own report
	if err != nil {
		t.Fatal(err, out.String(), said.String())
	}

	return got
}

func provedSetup(t *testing.T) context.Context {
	t.Helper()

	_, ctx := installSetup(t, "")
	rtlyIn(ctx, t, exitOK, cmdNew, "mylib")

	fake := fakeOf(ctx, t)
	fake.query = func(context.Context, string, ...string) ([]byte, error) {
		return []byte(`{"rule":{"name":"//:mylib",` +
			`"attribute":[{"name":"proved","booleanValue":true}]}}`), nil
	}

	return context.WithValue(ctx, builderKey{}, fake)
}

//nolint:paralleltest // provedSetup sets the environment
func TestCheckJSONReportsEveryErrorOfARun(t *testing.T) {
	ctx := provedSetup(t)

	var argv []string

	failed := goalReport(fakeTester(ctx, bazelBuildFailed, refusedBuild, &argv), t, exitRefused,
		cmdCheck, "mylib", flagJSON)
	if failed.Complete || len(failed.Goals) != 1 || failed.Goals[0].Function != "g" ||
		len(failed.Errors) != 1 || failed.Raw == "" || failed.At.IsZero() {
		t.Error(failed)
	}

	if !slices.Contains(argv, keepGoing) || slices.Contains(argv, flagJSON) {
		t.Error(argv)
	}
}

//nolint:paralleltest // provedSetup sets the environment
func TestCheckJSONNamesTheTargetsItProved(t *testing.T) {
	ctx := provedSetup(t)
	built := `{"id":{"targetCompleted":{"label":"//:mylib"}},"completed":{"success":true}}` +
		"\nINFO: done\n"

	var argv []string

	passed := goalReport(fakeTester(ctx, exitOK, built, &argv), t, exitOK,
		cmdCheck, flagJSON, "mylib")
	if !passed.Complete || len(passed.Goals) != 0 ||
		!slices.Equal(passed.Targets, []string{"//:mylib"}) {
		t.Error(passed)
	}

	kept, _, found := goals.Last("mylib")
	if !found || !slices.Equal(kept.Targets, passed.Targets) {
		t.Error("the run was not kept", found, kept)
	}
}

//nolint:paralleltest // provedSetup sets the environment
func TestTestJSONListsTheTestTargets(t *testing.T) {
	ctx := provedSetup(t)
	out := `{"id":{"testSummary":{"label":"//:ok"}},"testSummary":{"overallStatus":"PASSED"}}` +
		"\n//:bad FAILED in 1.0s\n"

	var argv []string

	got := goalReport(fakeTester(ctx, bazelTestsFailed, out, &argv), t, exitRefused,
		cmdTest, "mylib", flagJSON)
	if len(got.Tests) != 2 || got.Tests[0].State != goals.Checked ||
		got.Tests[1].Target != "//:bad" || got.Tests[1].State != goals.Failed {
		t.Error(got.Tests)
	}
}

//nolint:paralleltest // provedSetup sets the environment
func TestCheckReportWritesThreeFilesAlsoWhenTheCheckFails(t *testing.T) {
	ctx := provedSetup(t)

	var argv []string

	said := rtlyIn(fakeTester(ctx, bazelBuildFailed, refusedBuild, &argv), t, exitRefused,
		cmdCheck, "mylib", flagReport)
	if strings.Contains(read(t, "mylib/.rtly/report/report.sarif"), "did not finish") {
		t.Error("a proof that failed is a check that ended")
	}

	if !strings.Contains(said, ".rtly/report/report.sarif") {
		t.Fatal(said)
	}

	for name, want := range map[string]string{
		"report.md": "goal in", "report.json": `"open-goal"`, "report.sarif": `"version": "2.1.0"`,
	} {
		text, err := fs.ReadFile(os.DirFS("mylib"), ".rtly/report/"+name)
		if err != nil || !strings.Contains(string(text), want) {
			t.Error(name, err, string(text))
		}
	}
}

//nolint:paralleltest // provedSetup sets the environment
func TestCheckJSONTimesOnlyTheChecksThatRanNow(t *testing.T) {
	ctx := provedSetup(t)
	action := func(kind string, start time.Time, took time.Duration) string {
		return `{"id":{"actionCompleted":{"label":"//:mylib"}},"action":{"type":"` + kind +
			`","startTime":"` + start.Format(time.RFC3339Nano) +
			`","endTime":"` + start.Add(took).Format(time.RFC3339Nano) + `"}}` + "\n"
	}
	later, cached := time.Now().Add(time.Hour), time.Now().Add(-time.Hour)
	built := builtEvent("//:mylib") +
		action("RattleContracts", later, time.Second) +
		action("RattleTheorem", later, 2*time.Second) +
		action("RattleObject", later, time.Minute) +
		action("RattleTyping", cached, time.Minute)

	var argv []string

	got := goalReport(fakeTester(ctx, exitOK, built, &argv), t, exitOK, cmdCheck, flagJSON, "mylib")
	if got.CheckTimes["//:mylib"] != 3*time.Second || !slices.Contains(argv, allActions) {
		t.Error(got.CheckTimes, argv)
	}
}

func TestAnAnttReportNamesFilesFromTheRepositoryRoot(t *testing.T) {
	_, ctx := installSetup(t, "")
	put(t, "repo/.git/HEAD", "ref: refs/heads/main\n")
	put(t, "repo/proofs/tiny/antt-project.json", "{}")
	put(t, "repo/proofs/tiny/src/Lib.antt", "mod Lib where")
	t.Chdir("repo/proofs/tiny")

	var argv []string

	refused := fakeTester(ctx, anttRefused, "error: no\n --> src/Lib.antt:2:1\n", &argv)
	rtlyIn(refused, t, exitRefused, cmdCheck, flagReport)

	sarif, err := fs.ReadFile(os.DirFS("."), ".rtly/report/report.sarif")
	if err != nil || !strings.Contains(string(sarif), `"uri": "proofs/tiny/src/Lib.antt"`) {
		t.Error(err, string(sarif))
	}
}

func TestACargoRattleProjectWritesNoReport(t *testing.T) {
	_, ctx := installSetup(t, "")
	put(t, "crate/Cargo.toml", "[package]\nname = \"crate\"\n")
	put(t, "crate/src/lib.rs", "fn one() {}\n")
	t.Chdir("crate")

	has(t, rtlyIn(ctx, t, exitUsage, cmdCheck, flagReport), "no Rattle project")

	_, err := os.Stat(".rtly")
	if err == nil {
		t.Error("a report was written for a project rtly did not check")
	}
}

//nolint:paralleltest // provedSetup sets the environment
func TestACheckThatBazelCutOffSaysItDidNotFinish(t *testing.T) {
	const crashed = 37

	var argv []string

	ctx := fakeTester(provedSetup(t), crashed, refusedBuild, &argv)
	for _, command := range []string{cmdCheck, cmdTest} {
		if !goalReport(ctx, t, exitRefused, command, "mylib", flagJSON).CutOff {
			t.Error(command, "does not say that it was cut off")
		}
	}

	ended := fakeTester(ctx, bazelBuildFailed, refusedBuild, &argv)

	said := rtlyIn(ended, t, exitRefused, cmdCheck, "mylib", flagJSON)
	if strings.Contains(said, "CutOff") {
		t.Error("a check that ran to its end:", said)
	}

	rtlyIn(ctx, t, exitRefused, cmdCheck, "mylib", flagReport)

	sarif := read(t, "mylib/.rtly/report/report.sarif")
	if !strings.Contains(sarif, "did not finish") || !strings.Contains(sarif, "a second one") {
		t.Error(sarif)
	}
}
