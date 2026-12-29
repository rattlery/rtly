package main

import (
	"bytes"
	"context"
	"log"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/core/recheck"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const (
	memorySafe  = "memory safe, no undefined behaviour"
	bazelClaims = `{"compiler_hash":"` + compilerHash + `","properties":[{"name":"` + memorySafe +
		`","status":"proved","covers":"lib"}]}`
	hangLimit = 5 * time.Second
	fakeFile  = "fake"
	loadRules = "load(\"@rattle//bazel:rules.bzl\", \"rattle_library\")\n"
)

func twoLibraries(t *testing.T, mode string, secondProved bool) (string, error) {
	t.Helper()

	claim := func(lib string) string {
		return `{"name":"` + lib + "::" + memorySafe + `","status":"proved","covers":"` + lib + `"}`
	}

	return recheckFiles(t,
		`{"compiler_hash":"`+compilerHash+`","properties":[`+claim("a")+","+claim("b")+`]}`,
		map[string]string{
			"a/" + buildBazel: loadRules + "rattle_library(name = \"a\")\n",
			"b/" + buildBazel: loadRules + "rattle_library(name = \"b\")\n",
			fakeFile:          mode,
		},
		recheck.Property{Name: "a::" + memorySafe, Proved: true},
		recheck.Property{Name: "b::" + memorySafe, Proved: secondProved},
	)
}

func TestRecheckProvesEveryLibraryOfAPackage(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := twoLibraries(t, "", true)
	if err != nil || !strings.Contains(out, "matches Rattlery's verdict") ||
		strings.Count(out, "reproduced "+statusProof) != 2 {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestRecheckFailsTheLibraryWhoseProofIsRefused(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := twoLibraries(t, "refuse //b:b", false)
	if finish(cmdRecheck, err, exitRefused) != exitRefused ||
		!strings.Contains(out, "did not reproduce here: b::"+memorySafe+"\n") ||
		!strings.Contains(out, "a::"+memorySafe+": claimed proved, reproduced "+statusProof) ||
		strings.Contains(out, "matches Rattlery's verdict") {
		t.Fatalf("%v: %q", err, out)
	}
}

// The test binary stands in for bazel, and the package's "fake" file says how that bazel ends.
func fakeBazel() (int, bool) {
	if len(os.Args) < 2 || os.Args[1] != "--batch" {
		return 0, false
	}

	out := log.New(os.Stderr, "", 0)
	target := os.Args[len(os.Args)-1]

	mode := fakeMode(target)
	if mode == "testsfail" {
		_, _ = os.Stdout.WriteString("//:lib_test   FAILED in 0.1s\n") //nolint:errcheck // a fake

		return 3, true
	}

	return fakeEnd(mode, target, out), true
}

func fakeEnd(mode, target string, out *log.Logger) int {
	switch mode {
	case "refuse":
		out.Println("ERROR: BUILD:1:1: Checking the contracts of " + target + " failed: (Exit 1)")
		out.Println("error: `f` has goals that its tactic doesn't prove")

		return 1
	case "slow":
		time.Sleep(300 * time.Millisecond)
	case "hang":
		time.Sleep(time.Minute)
	case "killed":
		killSelf()
	case "nocc":
		out.Println("Auto-Configuration Error: Cannot find gcc or CC; either correct your path")

		return 37
	case "crash":
		out.Println("out of memory")

		return 37
	default:
	}

	// Real bazel test exits 4 when a package has no test.
	built := []string{"//:lib", "//a:a", "//b:b"}
	if os.Args[len(os.Args)-2] != verbBuild || !slices.Contains(built, target) {
		return 4
	}

	return 0
}

func killSelf() {
	self, err := os.FindProcess(os.Getpid())
	if err == nil && self.Kill() == nil {
		time.Sleep(time.Minute)
	}
}

func fakeMode(target string) string {
	mode, _ := os.ReadFile(fakeFile) //nolint:errcheck // no file is a passing build

	for line := range strings.Lines(string(mode)) {
		how, only, _ := strings.Cut(strings.TrimSpace(line), " ")
		if only == "" || only == target {
			return how
		}
	}

	return ""
}

func bazelRecheck(t *testing.T, mode string) (string, error) {
	t.Helper()

	return recheckFiles(t, bazelClaims, map[string]string{
		buildBazel: loadRules + "rattle_library(name = \"lib\")\n",
		fakeFile:   mode,
	}, recheck.Property{Name: memorySafe, Proved: true})
}

func recheckFiles(
	t *testing.T, claimed string, files map[string]string, verdict ...recheck.Property,
) (string, error) {
	t.Helper()
	t.Chdir(t.TempDir())

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {
			Time:   time.Time{},
			Claims: claimed,
			Data:   fetchtest.TarFiles(t, "module lib\n", "name = \"x\"\n", files),
		},
	})
	hub.AddRecheck(t, libName, ver100, verdictLine(t, hub, verdict...))

	spec, err := fetch.ParseSpec(libName + "@" + ver100)
	if err != nil {
		t.Fatal(err)
	}

	rattle, cache := t.TempDir(), t.TempDir()

	var limit time.Duration
	if strings.HasPrefix(files[fakeFile], "hang") {
		limit = hangLimit
	}

	pick := func(
		_ string, opts claims.Options,
	) (prover, string, error) {
		runner := &bazelRunner{
			path: self, rattle: rattle, cache: cache, opts: opts,
			out: nil, warn: nil, ticks: nil, free: nil, memory: nil, tick: 0, limit: limit,
		}

		return runner, localHash, nil
	}

	var out bytes.Buffer

	err = runRecheck(context.Background(), &out, hub.Client(), pick, spec)

	return out.String(), err
}

func TestRecheckBuildsABazelVersionWithoutTests(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := bazelRecheck(t, "")
	if err != nil || !strings.Contains(out, "matches Rattlery's verdict") {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestRecheckNamesAMissingCompiler(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := bazelRecheck(t, "nocc")

	said := strings.Contains(out, errNoCompiler.Error()) &&
		!strings.Contains(out, "Auto-Configuration")
	if finish(cmdRecheck, err, exitRefused) != exitCannotRun || !said {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestRecheckTellsRefusedFromFailedRun(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := bazelRecheck(t, "refuse")
	if finish(cmdRecheck, err, exitRefused) != exitRefused ||
		!strings.Contains(out, "did not reproduce") {
		t.Fatalf("%v: %q", err, out)
	}

	out, err = bazelRecheck(t, "crash")

	cannot := finish(cmdRecheck, err, exitRefused) == exitCannotRun
	if !cannot || strings.Contains(out, "did not reproduce") ||
		!strings.Contains(err.Error(), "out of memory") {
		t.Fatalf("%v: %q", err, out)
	}
}
