package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/lock"
)

const (
	runHelperEnv = "RTLY_TEST_RUN_HELPER"
	oneProgram   = "rattle_binary(name = \"hello\")\n"
)

func TestRunBuildsOnceAndTouchesNothing(t *testing.T) {
	bench, ctx := installSetup(t, oneProgram)

	var started [][]string

	ctx = context.WithValue(ctx, launchKey{}, func(path string, args, _ []string) error {
		started = append(started, append([]string{path}, args...))

		return nil
	})
	project := t.TempDir()
	t.Chdir(project)

	for range 2 {
		runQuietly(ctx, t, cmdRun, widgets, dashes, "-h", flagQuietShort)
	}

	if len(bench.built) != 1 || len(started) != 2 || !slices.Equal(started[0], started[1]) ||
		!slices.Equal(started[0][1:], []string{"hello", "-h", flagQuietShort}) {
		t.Fatal(bench.built, started)
	}

	untouchedBy(t, project, bench.bin)

	runCached(ctx, t)

	if len(bench.built) != 1 || len(started) != 3 {
		t.Fatal(bench.built, started)
	}

	has(t, mustRun(t, cmdCache, cacheClean), "Programs rtly run built: 1 file")

	var out, said strings.Builder

	code := run(ctx, []string{cmdRun, widgets, flagOffline}, strings.NewReader(""), &out, &said)
	if code != exitNetwork || len(started) != 3 {
		t.Fatal(code, said.String())
	}

	has(t, said.String(), "needs the network")
}

// runCached is an offline run, which fetches nothing and says so.
func runCached(ctx context.Context, t *testing.T) {
	t.Helper()

	var out, told strings.Builder

	code := run(ctx, []string{cmdRun, widgets, flagOffline}, strings.NewReader(""), &out, &told)
	if code != exitOK {
		t.Fatal(code, told.String())
	}

	has(t, told.String(), "Cached")
	lacks(t, told.String(), "Fetched")
}

// runQuietly runs rtly and checks that it left standard output to the program.
func runQuietly(ctx context.Context, t *testing.T, args ...string) {
	t.Helper()

	var out, said strings.Builder

	code := run(ctx, args, strings.NewReader(""), &out, &said)
	if code != exitOK || out.Len() != 0 || !strings.Contains(said.String(), widgets) {
		t.Fatal(code, out.String(), said.String())
	}
}

func untouchedBy(t *testing.T, project, bin string) {
	t.Helper()

	left, err := os.ReadDir(project)
	if err != nil || len(left) != 0 {
		t.Fatal(left, err)
	}

	_, err = os.Stat(bin)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestRunSaysWhichPrograms(t *testing.T) { //nolint:paralleltest // t.Chdir
	for build, want := range map[string]struct {
		text string
		code int
	}{
		"": {"holds no program", exitRefused},
		oneProgram + "rattle_binary(name = \"two\")\n": {"hello, two", exitUsage},
	} {
		_, ctx := installSetup(t, build)

		out := rtlyIn(ctx, t, want.code, cmdRun, widgets)
		if !strings.Contains(out, want.text) {
			t.Fatal(out)
		}
	}
}

func TestRunNamesTheProgramFaultBesideArguments(t *testing.T) { //nolint:paralleltest // t.Chdir
	_, ctx := installSetup(t, oneProgram+"rattle_binary(name = \"two\")\n")

	has(t, rtlyIn(ctx, t, exitUsage, cmdRun, widgets, dashes, "60"), "several programs: hello, two")
	has(t, rtlyIn(ctx, t, exitUsage, cmdRun, widgets, flagBin, "nope", dashes, "--x"),
		"has no program nope")
}

func TestRunOfflineFindsWhatBinBuilt(t *testing.T) { //nolint:paralleltest // t.Chdir
	bench, ctx := installSetup(t, oneProgram+"rattle_binary(name = \"two\")\n")

	const second = "two"

	var started []string

	ctx = context.WithValue(ctx, launchKey{}, func(path string, _, _ []string) error {
		started = append(started, filepath.Base(path))

		return nil
	})

	rtlyIn(ctx, t, exitOK, cmdRun, widgets, flagBin, second)
	rtlyIn(ctx, t, exitOK, cmdRun, widgets, flagOffline)

	if len(bench.built) != 1 || !slices.Equal(started, []string{second, second}) {
		t.Fatal(bench.built, started)
	}

	rtlyIn(ctx, t, exitOK, cmdRun, widgets, flagBin, "hello")
	has(t, rtlyIn(ctx, t, exitUsage, cmdRun, widgets, flagOffline), "built here: hello, two")
}

func TestRunTakesTheShortNameOfALockedPackage(t *testing.T) { //nolint:paralleltest // t.Chdir
	bench, ctx := installSetup(t, oneProgram)
	ctx = context.WithValue(ctx, launchKey{}, func(string, []string, []string) error { return nil })

	err := lock.Write(".", lock.File{Packages: []lock.Package{{
		Name: widgets, Version: ver100, SHA256: strings.Repeat("a", 64),
		Publisher: "github:1", Index: 1, Direct: true,
	}}})
	if err != nil {
		t.Fatal(err)
	}

	rtlyIn(ctx, t, exitOK, cmdRun, "widgets")

	if len(bench.built) != 1 {
		t.Fatal(bench.built)
	}
}

// TestRunHelper is rtly in a process of its own, which the program then replaces.
func TestRunHelper(t *testing.T) { //nolint:paralleltest // t.Chdir
	if os.Getenv(runHelperEnv) == "" {
		t.Skip("run by TestRunPassesThrough")
	}

	_, ctx := installSetup(t, oneProgram)

	fake, ok := ctx.Value(builderKey{}).(builder)
	if !ok {
		t.Fatal("no builder")
	}

	fake.build = func(_ context.Context, root string, _ ...string) error {
		script := filepath.Join(root, "bazel-bin", "hello")
		put(t, script, "#!/bin/sh\nread -r line\necho \"$line $*\"\nexit 7\n")

		return nil
	}

	args := []string{cmdRun, widgets, dashes, "x y", "--witness-key", "k", flagForce}
	code := run(context.WithValue(ctx, builderKey{}, fake), args, os.Stdin, os.Stdout, os.Stderr)

	os.Exit(code) //nolint:revive // the process under test
}

func TestRunPassesThrough(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == osWindows {
		t.Skip("programs run on Linux, and the test program is a shell script")
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	var out strings.Builder

	//nolint:gosec // this test binary
	cmd := exec.CommandContext(t.Context(), self, "-test.run=^TestRunHelper$")
	cmd.Env = append(os.Environ(), runHelperEnv+"=1", "TMPDIR="+t.TempDir())
	cmd.Stdin, cmd.Stdout = strings.NewReader("typed\n"), &out

	var exit *exec.ExitError

	err = cmd.Run()
	if !errors.As(err, &exit) || exit.ExitCode() != 7 ||
		out.String() != "typed x y --witness-key k --force\n" {
		t.Fatal(err, out.String())
	}
}
