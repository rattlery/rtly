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
)

// The test binary stands in for bazel, and the package's "fake" file says how that bazel ends.
func fakeBazel() (int, bool) {
	if len(os.Args) < 2 || os.Args[1] != "--batch" {
		return 0, false
	}

	mode, _ := os.ReadFile("fake") //nolint:errcheck // no file is a passing build

	out := log.New(os.Stderr, "", 0)

	switch string(mode) {
	case "refuse":
		out.Println("ERROR: BUILD:1:1: Checking the contracts of //:lib failed: (Exit 1)")
		out.Println("error: `f` has goals that its tactic doesn't prove")

		return 1, true
	case "slow":
		time.Sleep(300 * time.Millisecond)
	case "crash":
		out.Println("out of memory")

		return 37, true
	default:
	}

	// Real bazel test exits 4 when a package has no test.
	if !slices.Equal(os.Args[len(os.Args)-2:], []string{"build", "//:lib"}) {
		return 4, true
	}

	return 0, true
}

func bazelRecheck(t *testing.T, mode string) (string, error) {
	t.Helper()
	t.Chdir(t.TempDir())

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {
			Time:   time.Time{},
			Claims: bazelClaims,
			Data: fetchtest.TarFiles(t, "module lib\n", "name = \"x\"\n", map[string]string{
				buildBazel: "load(\"@rattle//bazel:rules.bzl\", \"rattle_library\")\n" +
					"rattle_library(name = \"lib\")\n",
				"fake": mode,
			}),
		},
	})
	proved := recheck.Property{Name: memorySafe, Proved: true}
	hub.AddRecheck(t, libName, ver100, verdictLine(t, hub, proved))

	spec, err := fetch.ParseSpec(libName + "@" + ver100)
	if err != nil {
		t.Fatal(err)
	}

	rattle, cache := t.TempDir(), t.TempDir()
	pick := func(
		_ string, claimed []claims.Property, opts claims.Options,
	) (recheck.Runner, string, error) {
		runner := &bazelRunner{
			path: self, rattle: rattle, cache: cache, claimed: claimed, opts: opts,
			out: nil, warn: nil, ticks: nil, free: nil, tick: 0,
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
