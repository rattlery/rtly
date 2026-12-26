package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/say"
)

const refusedBuild = "ERROR: BUILD:1:1: Checking the contracts of //:lib failed: (Exit 1)\n" +
	"error: `g` has goals that its tactic doesn't prove\n --> src/lib.rt:2:4\n    goal ensures, line 2\n\n" +
	"error: a second one\nERROR: Build did NOT complete successfully\n"

func fakeTester(ctx context.Context, code int, out string, argv *[]string) context.Context {
	return context.WithValue(ctx, testerKey{},
		tester(func(_ context.Context, _ string, w io.Writer, args []string) (int, error) {
			*argv = args

			say.Printf(w, "%s", out)

			return code, nil
		}))
}

func fakeRules(ctx context.Context, t *testing.T, rules string) context.Context {
	t.Helper()

	fake := fakeOf(ctx, t)
	fake.query = func(context.Context, string, ...string) ([]byte, error) {
		return []byte(rules), nil
	}

	return context.WithValue(ctx, builderKey{}, fake)
}

func ruleLine(name, attribute string) string {
	return `{"rule":{"name":"` + name + `","attribute":[` + attribute + `]}}` + "\n"
}

const (
	provedAttr   = `{"name":"proved","booleanValue":true}`
	notOnBuild   = provedAttr + `,{"name":"proves_on_build","booleanValue":false}`
	ofRattleTest = provedAttr + `,{"name":"generator_function","stringValue":"rattle_test"}`
)

func testProject(t *testing.T) context.Context {
	t.Helper()

	_, ctx := installSetup(t, "")
	rtlyIn(ctx, t, exitOK, cmdNew, "mylib")
	t.Chdir("mylib/src")

	return fakeRules(ctx, t, ruleLine("//:mylib", provedAttr)+
		ruleLine("//:mylib.tests", provedAttr)+ruleLine("//:mylib_test_harness", ofRattleTest))
}

func TestTestSaysWhatHappened(t *testing.T) { //nolint:paralleltest // t.Chdir
	ctx := testProject(t)

	var argv []string

	passed := fakeTester(ctx, exitOK,
		"//:a   PASSED in 0.1s\n//:b   FLAKY, failed in 1 out of 2 in 0.1s\n", &argv)
	has(t, rtlyIn(passed, t, exitOK, cmdTest),
		"2 tests passed", "Flaky", "//:b", "Proofs hold for 1 target: //:mylib")

	if !slices.Contains(argv, everything) || !slices.Contains(argv, "--run_validations") {
		t.Fatal(argv)
	}

	rtlyIn(passed, t, exitOK, cmdTest, "--offline", dashes, "//:one")

	if slices.Contains(argv, everything) || argv[len(argv)-1] != "//:one" {
		t.Fatal(argv)
	}

	out := rtlyIn(passed, t, exitOK, cmdTest, dashes, "--norun_validations")
	has(t, out, "cannot tell which proofs")

	none := fakeTester(ctx, bazelNoTests, "ERROR: No test targets were found\n", &argv)
	has(t, rtlyIn(none, t, exitOK, cmdTest), "no tests")
}

func TestTestAndCheckTellFailuresApart(t *testing.T) { //nolint:paralleltest // t.Chdir
	ctx := testProject(t)

	var argv []string

	out := rtlyIn(fakeTester(ctx, exitRefused, refusedBuild, &argv), t, exitRefused, cmdTest)
	has(t, out, "goal ensures", "src/lib.rt:2:4", "a proof failed in //:lib",
		"run rtly test again")

	if strings.Contains(out, "a second one") || strings.Contains(out, "bazel test") {
		t.Fatal(out)
	}

	failed := fakeTester(ctx, bazelTestsFailed, "==== Test output for //:unit:\nassert at x.rt:3\n"+
		"====\n//:unit   FAILED in 0.1s\n", &argv)
	has(t, rtlyIn(failed, t, exitRefused, cmdTest), "x.rt:3", "tests failed in //:unit")

	broken := fakeTester(ctx, exitRefused, "ERROR: BUILD:3:1: name 'x' is not defined\n", &argv)
	has(t, rtlyIn(broken, t, exitRefused, cmdCheck),
		"is not defined", "the build failed", "run rtly check again")

	bad := fakeTester(ctx, bazelBadCommand, "ERROR: Unrecognized option\n", &argv)
	has(t, rtlyIn(bad, t, exitUsage, cmdCheck), "Bazel refused the command")
}

func TestCheckBuildsAndSaysWhatItProved(t *testing.T) { //nolint:paralleltest // t.Chdir
	ctx := testProject(t)

	before, err := os.ReadFile("../.bazelrc")
	if err != nil {
		t.Fatal(err)
	}

	var argv []string

	ctx = fakeTester(ctx, exitOK, "", &argv)
	has(t, rtlyIn(ctx, t, exitOK, cmdCheck), "Proofs hold for 1 target: //:mylib")

	after, err := os.ReadFile("../.bazelrc")
	if err != nil || !bytes.Equal(after, before) || argv[1] != cmdBuild {
		t.Fatal(err, string(after), argv)
	}

	off := rtlyIn(fakeRules(ctx, t, ruleLine("//:mylib", notOnBuild)), t, exitOK, cmdCheck)
	has(t, off, "No proofs were checked", "//:mylib (proves_on_build = False)")

	has(t, rtlyIn(fakeRules(ctx, t, ""), t, exitRefused, cmdCheck), "nothing was proved")
}

func TestCheckWithoutBazelUsesAntt(t *testing.T) {
	_, ctx := installSetup(t, "")
	put(t, "tiny/antt-project.json", "{}")
	t.Chdir("tiny")

	var argv []string

	has(t, rtlyIn(ctx, t, exitRefused, cmdCheck), "nothing was proved")
	put(t, "src/Lib.antt", "mod Lib where")

	has(t, rtlyIn(fakeTester(ctx, exitOK, "", &argv), t, exitOK, cmdCheck), "Proofs hold")

	refused := fakeTester(ctx, anttRefused, "error: no\n --> src/Lib.antt:2:1\n", &argv)
	has(t, rtlyIn(refused, t, exitRefused, cmdTest), "src/Lib.antt:2:1", "antt refused a proof")
}

func TestTestAndCheckNeedLinux(t *testing.T) {
	t.Chdir(t.TempDir())

	ctx := context.WithValue(context.Background(), machineKey{},
		machine{goos: osWindows, goarch: "arm64", cpuinfo: ""})

	for _, name := range []string{cmdTest, cmdCheck} {
		has(t, rtlyIn(ctx, t, exitUnsupported, name), "only on x86-64 Linux", "AVX2")
	}
}
