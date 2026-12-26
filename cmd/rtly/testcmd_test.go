package main

import (
	"context"
	"io"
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
		tester(func(_ context.Context, _ string, w io.Writer, args []string) (int, error) {
			*argv = args

			say.Printf(w, "%s", out)

			return code, nil
		}))
}

func TestTestSaysWhatHappened(t *testing.T) {
	_, ctx := installSetup(t, "")
	rtlyIn(ctx, t, exitOK, cmdNew, "mylib")
	t.Chdir("mylib/src")

	var argv []string

	passed := fakeTester(
		ctx,
		exitOK,
		"//:a   PASSED in 0.1s\n//:b   (cached) PASSED in 0.1s\n",
		&argv,
	)
	has(t, rtlyIn(passed, t, exitOK, cmdTest, dashes, "--test_filter=a"), "2 tests passed")

	if !slices.Contains(argv, "//...") || argv[len(argv)-1] != "--test_filter=a" {
		t.Fatal(argv)
	}

	none := fakeTester(ctx, bazelNoTests, "ERROR: No test targets were found\n", &argv)
	has(t, rtlyIn(none, t, exitOK, cmdTest), "no tests")

	failed := fakeTester(ctx, bazelTestsFailed, "//:a   FAILED in 0.1s\n", &argv)
	has(t, rtlyIn(failed, t, exitRefused, cmdTest), "//:a   FAILED", "the tests failed")

	out := rtlyIn(fakeTester(ctx, exitRefused, refusedBuild, &argv), t, exitRefused, cmdTest)
	has(t, out, "//:lib failed", "goal ensures", "src/lib.rt:2:4", "bazel test")

	if strings.Contains(out, "a second one") {
		t.Fatal(out)
	}
}

func TestCheckProvesAfterTheDryRun(t *testing.T) {
	_, ctx := installSetup(t, "")
	rtlyIn(ctx, t, exitOK, cmdNew, "github.com/acme/mylib")
	t.Chdir("mylib")
	put(t, "LICENSE", "x")

	proved := 0
	ctx = context.WithValue(ctx, gatherKey{}, gatherer(
		func(context.Context, string) (claims.Report, error) {
			proved++

			return claims.Report{Claims: nil, Libraries: []string{"//:mylib"}, Warnings: nil}, nil
		}))

	out := rtlyIn(ctx, t, exitOK, cmdCheck)
	has(t, out, "//:mylib", "Dry run: nothing was sent.")

	if proved != 1 || strings.Contains(out, "did not build or prove") {
		t.Fatal(proved, out)
	}
}

func TestTestAndCheckNeedLinux(t *testing.T) {
	t.Chdir(t.TempDir())

	ctx := context.WithValue(context.Background(), machineKey{},
		machine{goos: osWindows, goarch: "arm64", cpuinfo: ""})

	for _, name := range []string{cmdTest, cmdCheck} {
		has(t, rtlyIn(ctx, t, exitUnsupported, name), "only on x86-64 Linux", "rtly init --ci")
	}
}
