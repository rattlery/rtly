package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/say"
)

const refusedBuild = "ERROR: BUILD:1:1: Checking the contracts of //:lib failed: (Exit 1)\n" +
	"error: `g` has goals that its tactic doesn't prove\n --> src/lib.rt:2:4\n    goal ensures, line 2\n\n" +
	"error: a second one\nERROR: Build did NOT complete successfully\n"

func fakeTester(ctx context.Context, code int, out string, argv *[]string) context.Context {
	return context.WithValue(ctx, testerKey{},
		tester(func(_ context.Context, _ string, writer io.Writer, args []string) (int, error) {
			*argv = args
			shown := []string{}
			events := []string{}

			for line := range strings.Lines(out) {
				if strings.HasPrefix(line, `{"id"`) {
					events = append(events, line)
				} else {
					shown = append(shown, line)
				}
			}

			for _, arg := range args {
				if path, found := strings.CutPrefix(arg, eventsFlag); found {
					err := os.WriteFile(path, []byte(strings.Join(events, "")), 0o600)
					if err != nil {
						return 0, fmt.Errorf("write the record: %w", err)
					}
				}
			}

			say.Printf(writer, "%s", strings.Join(shown, ""))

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

func builtEvent(name string) string {
	return `{"id":{"targetCompleted":{"label":"` + name + `"}},"completed":{"success":true}}` + "\n"
}

func testEvent(name, status string) string {
	return `{"id":{"testSummary":{"label":"` + name + `"}},"testSummary":{"overallStatus":"` +
		status + `"}}` + "\n"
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

	passed := fakeTester(ctx, exitOK, builtEvent("//:mylib")+builtEvent("//:one")+
		testEvent("//:a", "PASSED")+testEvent("//:b", "FLAKY"), &argv)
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
	has(t, out, "your own Bazel options", "does not say which proofs")

	none := fakeTester(ctx, bazelNoTests, "ERROR: No test targets were found\n", &argv)
	has(t, rtlyIn(none, t, exitOK, cmdTest), "ran no tests", "filtered out")

	silent := fakeTester(ctx, exitOK, builtEvent("//:mylib"), &argv)
	out = rtlyIn(silent, t, exitOK, cmdTest)
	has(t, out, "cannot count the tests")

	if strings.Contains(out, "0 tests") {
		t.Fatal(out)
	}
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
	has(t, rtlyIn(bad, t, exitUsage, cmdCheck), "check your .bazelrc")
	has(t, rtlyIn(bad, t, exitUsage, cmdCheck, dashes, "--nope"), "what follows --")

	colour := fakeTester(ctx, bazelTestsFailed,
		"\x1b[0m//:unit   \x1b[0m\x1b[31m\x1b[1mFAILED\x1b[0m in 0.1s\n", &argv)
	has(t, rtlyIn(colour, t, exitRefused, cmdTest), "tests failed in //:unit")

	compiler := fakeTester(ctx, exitRefused,
		"ERROR: BUILD:3:1: Compiling x.c failed\nx.c:3:1: error: expected ';'\n", &argv)
	out = rtlyIn(compiler, t, exitRefused, cmdCheck)
	has(t, out, "x.c:3:1: error: expected ';'", "To see all of the output, run: bazel build")

	if strings.Contains(out, eventsFlag) {
		t.Fatal(out)
	}
}

func TestCheckBuildsAndSaysWhatItProved(t *testing.T) { //nolint:paralleltest // t.Chdir
	ctx := testProject(t)

	before, err := os.ReadFile("../.bazelrc")
	if err != nil {
		t.Fatal(err)
	}

	var argv []string

	ctx = fakeTester(ctx, exitOK, builtEvent("//:mylib")+builtEvent("//bad:lib"), &argv)
	has(t, rtlyIn(ctx, t, exitOK, cmdCheck), "Proofs hold for 1 target: //:mylib")

	after, err := os.ReadFile("../.bazelrc")
	if err != nil || !bytes.Equal(after, before) || argv[1] != cmdBuild {
		t.Fatal(err, string(after), argv)
	}

	off := rtlyIn(fakeRules(ctx, t, ruleLine("//:mylib", notOnBuild)), t, exitRefused, cmdCheck)
	has(t, off, "No proofs were checked", "//:mylib (proves_on_build = False)",
		"every proof here is left out")

	two := fakeRules(ctx, t, ruleLine("//:mylib", provedAttr)+ruleLine("//gone:lib", provedAttr))
	has(t, rtlyIn(two, t, exitRefused, cmdCheck, dashes, "--", "-//gone/..."),
		"Proofs hold for 1 of 2 targets: //:mylib", "//gone:lib (Bazel did not build it)")

	blind := fakeTester(ctx, exitOK, "", &argv)
	has(t, rtlyIn(blind, t, exitRefused, cmdCheck), "cannot tell which proofs", "no record")
	has(t, rtlyIn(blind, t, exitOK, cmdTest), "no record")

	for _, option := range []string{
		"--noexperimental_run_validations", "--experimental_run_validations=false",
		"--nobuild", "--noanalyze",
	} {
		out := rtlyIn(ctx, t, exitRefused, cmdCheck, dashes, option)
		has(t, out, "does not say which proofs")

		if strings.Contains(out, "Proofs hold") || !slices.Contains(argv, everything) {
			t.Fatal(out, argv)
		}
	}

	broken := fakeOf(ctx, t)
	broken.query = func(context.Context, string, ...string) ([]byte, error) {
		return nil, os.ErrPermission
	}
	has(t, rtlyIn(context.WithValue(ctx, builderKey{}, broken), t, exitRefused, cmdCheck),
		"bazel query failed")

	manual := fakeRules(ctx, t, ruleLine("//:mylib", provedAttr+
		`,{"name":"tags","stringListValue":["manual"]}`))
	has(t, rtlyIn(manual, t, exitOK, cmdCheck), "Proofs hold for 1 target: //:mylib")

	has(t, rtlyIn(fakeRules(ctx, t, ""), t, exitRefused, cmdCheck), "nothing was proved")
}

func TestCheckKeepsTargetsApartFromOptions(t *testing.T) { //nolint:paralleltest // t.Chdir
	var argv []string

	ctx := fakeTester(testProject(t), bazelNoTests, "", &argv)

	out := rtlyIn(ctx, t, exitOK, cmdTest, dashes, "--platforms", "//plat:linux")
	has(t, out, "//plat:linux follows --platforms", "with =")

	if !slices.Contains(argv, everything) {
		t.Fatal(argv)
	}

	rtlyIn(ctx, t, exitOK, cmdTest, dashes, ":lib_test")

	if argv[len(argv)-1] != "//src:lib_test" || slices.Contains(argv, everything) {
		t.Fatal(argv)
	}

	full := fakeTester(ctx, exitRefused, "ERROR: BUILD:1:1: Checking the typing of //:std failed: "+
		"No space left on device\n", &argv)
	out = rtlyIn(full, t, exitRefused, cmdCheck)
	has(t, out, "the build failed", "the disk is full")

	if strings.Contains(out, "a proof failed") {
		t.Fatal(out)
	}

	has(t, rtlyIn(ctx, t, exitOK, "help", cmdCheck), "cannot say that every proof was checked")
}

func TestTargetsAndFlagsAfterDashes(t *testing.T) { //nolint:paralleltest // t.Chdir
	var argv []string

	ctx := fakeTester(testProject(t), exitOK, builtEvent("//:mylib"), &argv)

	for given, want := range map[string]string{
		"lib_test": "//src:lib_test", "pkg:lib": "//src/pkg:lib", "...": "//src/...",
		"sub/...": "//src/sub/...", ":a": "//src:a", "//:z": "//:z",
	} {
		rtlyIn(ctx, t, exitOK, cmdTest, dashes, "-k", given)

		if argv[len(argv)-1] != want || slices.Contains(argv, everything) {
			t.Fatal(given, argv)
		}
	}

	rtlyIn(ctx, t, exitOK, cmdTest, dashes, "--test_arg", ":8080")

	if argv[len(argv)-1] != ":8080" || !slices.Contains(argv, everything) {
		t.Fatal(argv)
	}

	has(t, rtlyIn(ctx, t, exitOK, cmdCheck, dashes, "--jobs", "4", "--keep_going",
		"--color=yes", "--disk_cache", "d"), "Proofs hold for 1 target")

	for _, option := range []string{"--config=ci", "--remote_cache=x"} {
		has(t, rtlyIn(ctx, t, exitRefused, cmdCheck, dashes, option),
			"Run rtly check without "+option)
	}
}

func TestRedCheckNamesTheNextStep(t *testing.T) { //nolint:paralleltest // t.Chdir
	var argv []string

	ctx := fakeTester(testProject(t), exitOK, builtEvent("//:mylib"), &argv)
	off := ruleLine("//:off", notOnBuild)
	lib := ruleLine("//:mylib", provedAttr)
	manual := ruleLine("//:slow", provedAttr+`,{"name":"tags","stringListValue":["manual"]}`)

	has(t, rtlyIn(fakeRules(ctx, t, lib+off), t, exitRefused, cmdCheck),
		"Remove proves_on_build = False from //:off, or check the others by name: "+
			"rtly check -- //:mylib")

	unproved := ruleLine("//:no", `{"name":"proved","booleanValue":false}`)
	has(t, rtlyIn(fakeRules(ctx, t, unproved+off), t, exitRefused, cmdCheck),
		"Remove proved = False from //:no and proves_on_build = False from //:off")
	has(t, rtlyIn(fakeRules(ctx, t, lib+manual), t, exitRefused, cmdCheck),
		"Check them by name: rtly check -- //:slow")
	has(t, rtlyIn(fakeRules(ctx, t, ruleLine("//:t_harness", ofRattleTest)), t, exitRefused,
		cmdCheck), "no Rattle library or program to prove", "rtly test")

	alias := fakeOf(ctx, t)
	alias.query = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if strings.Contains(args[len(args)-1], "deps(") {
			return []byte(lib), nil
		}

		return nil, nil
	}
	has(t, rtlyIn(context.WithValue(ctx, builderKey{}, alias), t, exitRefused, cmdCheck,
		dashes, "//:short"), "Check the library itself: rtly check -- //:mylib")
}

func TestASlashedPackageIsReadAsBazelReadsIt(t *testing.T) { //nolint:paralleltest // t.Chdir
	ctx := testProject(t)
	put(t, "lib/core/BUILD.bazel", "")

	var argv []string

	ctx = fakeTester(ctx, exitOK, builtEvent("//:mylib"), &argv)

	rtlyIn(ctx, t, exitOK, cmdTest, dashes, "lib/core", "lib/one")

	if !slices.Contains(argv, "//src/lib/core") || !slices.Contains(argv, "//src:lib/one") {
		t.Fatal(argv)
	}
}

func TestCheckWithoutBazelUsesAntt(t *testing.T) {
	_, ctx := installSetup(t, "")
	put(t, "tiny/antt-project.json", "{}")
	t.Chdir("tiny")

	var argv []string

	has(t, rtlyIn(ctx, t, exitRefused, cmdCheck), "nothing was proved")
	put(t, "src/Lib.antt", "mod Lib where")

	admitted := "src/Lib.antt: 2 declaration(s) admitted, 0 rejected\n"
	has(t, rtlyIn(fakeTester(ctx, exitOK, admitted, &argv), t, exitOK, cmdCheck), "Proofs hold")

	empty := fakeTester(ctx, exitOK, "src/Lib.antt: 0 declaration(s) admitted, 0 rejected\n", &argv)
	for _, name := range []string{cmdTest, cmdCheck} {
		out := rtlyIn(empty, t, exitRefused, name)
		has(t, out, "admitted no declaration")

		if strings.Contains(out, "Proofs hold") || strings.Contains(out, "Passed") {
			t.Fatal(out)
		}
	}

	unread := fakeTester(ctx, anttBadCall, "src: no such folder\n", &argv)
	out := rtlyIn(unread, t, exitRefused, cmdCheck)
	has(t, out, "src: no such folder", "antt could not check the project")

	if strings.Contains(out, "what follows --") {
		t.Fatal(out)
	}

	has(t, rtlyIn(unread, t, exitUsage, cmdCheck, dashes, "--nope"), "what follows --")

	refused := fakeTester(ctx, anttRefused, "error: no\n --> src/Lib.antt:2:1\n", &argv)
	has(t, rtlyIn(refused, t, exitRefused, cmdTest), "src/Lib.antt:2:1", "antt refused the project")
}

func TestCheckStoppedHasNoVerdict(t *testing.T) { //nolint:paralleltest // t.Chdir
	var argv []string

	ctx, stop := context.WithCancel(testProject(t))
	defer stop()

	ctx = fakeTester(ctx, exitOK, builtEvent("//:mylib"), &argv)
	fake := fakeOf(ctx, t)
	fake.query = func(context.Context, string, ...string) ([]byte, error) {
		stop()

		return nil, context.Canceled
	}

	rtlyIn(context.WithValue(ctx, builderKey{}, fake), t, exitCannotRun, cmdCheck)

	for _, name := range []string{cmdTest, cmdCheck} {
		if finish(name, errStopped, exitRefused) != exitCannotRun ||
			finish(name, claims.ErrNoAntt, exitRefused) != exitUnsupported {
			t.Fatal(name)
		}
	}
}

func TestCheckFindsTheAnttProject(t *testing.T) {
	_, ctx := installSetup(t, "")
	put(t, "ws/MODULE.bazel", "")
	put(t, "ws/my tiny/antt-project.json", "{}")
	put(t, "ws/my tiny/src/Lib.antt", "mod Lib where")

	err := os.Symlink(filepath.Join("ws", "my tiny"), "linked")
	if err != nil {
		t.Log("no links here:", err)
	} else if !scanAntt("linked").found {
		t.Fatal("a linked project has no source")
	}

	put(t, "elsewhere/Lib.antt", "mod Lib where")
	put(t, "shared/antt-project.json", "{}")

	err = os.Symlink(filepath.Join("..", "elsewhere"), filepath.Join("shared", "src"))
	if err != nil {
		t.Log("no links here:", err)
	} else {
		var ran []string

		refused := fakeTester(ctx, anttRefused, "error: no\n", &ran)
		out := rtlyIn(refused, t, exitRefused, cmdCheck, "shared")
		has(t, out, "src is a linked folder", "no .antt file")

		if len(ran) != 0 || strings.Contains(out, "Proofs hold") {
			t.Fatal(out, ran)
		}
	}

	var seen []string

	has(t, rtlyIn(fakeTester(ctx, exitOK, "", &seen), t, exitRefused, cmdCheck, "ws/my tiny",
		dashes, "--version"), "cannot tell which proofs")

	t.Setenv("PATH", "")

	if !lacksAntt("ws/my tiny")() {
		t.Fatal("antt would not be fetched")
	}

	t.Chdir("ws/my tiny")

	var argv []string

	has(t, rtlyIn(fakeTester(ctx, anttCannotSay, "no answer\n", &argv), t, exitRefused, cmdCheck),
		"run: antt check", "my tiny'")

	if argv[0] != anttTool {
		t.Fatal(argv)
	}

	if got := pasted([]string{"/a b/antt", "it's"}); got != `'/a b/antt' 'it'\''s'` {
		t.Fatal(got)
	}
}

func TestUnreadableCountsInSourceFolders(t *testing.T) {
	t.Parallel()

	walked := anttSources{root: "p", unread: "", linked: "", found: false}
	if walked.visit("p/cache", nil, os.ErrPermission) != nil || walked.unreadError() != nil {
		t.Fatal(walked)
	}

	if walked.visit("p/src/x", nil, os.ErrPermission) != nil || walked.unreadError() == nil ||
		!strings.Contains(walked.unreadError().Error(), "move it out of the project") {
		t.Fatal(walked)
	}
}

func TestTestAndCheckNeedLinux(t *testing.T) {
	t.Chdir(t.TempDir())

	ctx := context.WithValue(context.Background(), machineKey{},
		machine{goos: osWindows, goarch: "arm64", cpuinfo: "", meminfo: ""})

	for _, name := range []string{cmdTest, cmdCheck} {
		has(t, rtlyIn(ctx, t, exitUnsupported, name), "only on x86-64 Linux", "AVX2")
	}
}

func TestAnExcludedTargetStaysExcluded(t *testing.T) { //nolint:paralleltest // t.Chdir
	ctx := testProject(t)

	var asked []string

	fake := fakeOf(ctx, t)
	fake.query = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		asked = append(asked, args[len(args)-1])

		return []byte(ruleLine("//:mylib", provedAttr)), nil
	}

	ctx = context.WithValue(ctx, builderKey{}, fake)

	var argv []string

	passed := fakeTester(ctx, exitOK, builtEvent("//:mylib"), &argv)
	rtlyIn(passed, t, exitOK, cmdCheck, dashes, "//...", "-//bad:x")

	if !strings.Contains(strings.Join(asked, " "), "set(//...) except set(//bad:x)") {
		t.Error(asked)
	}
}

func TestShortHelpListsTestAndCheck(t *testing.T) {
	t.Parallel()

	var out strings.Builder

	printHelp(&out)

	for _, want := range []string{"\n  test ", "\n  check "} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in %s", want, out.String())
		}
	}
}

func TestTestAddsTheCacheLine(t *testing.T) {
	ctx := testProject(t)

	t.Setenv("CI", "")

	var argv []string

	passed := fakeTester(ctx, exitOK, builtEvent("//:mylib"), &argv)

	put(t, "../.bazelrc", "")
	rtlyIn(passed, t, exitOK, cmdCheck)

	if rc := read(t, "../.bazelrc"); strings.Contains(rc, ".rtly/bazelrc") {
		t.Fatalf("check wrote %q", rc)
	}

	rtlyIn(passed, t, exitOK, cmdTest)
	has(t, read(t, "../.bazelrc"), "try-import %workspace%/.rtly/bazelrc")
}
