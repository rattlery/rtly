package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/toolchain"
)

func rattleDir(t *testing.T) string {
	t.Helper()

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}

	return filepath.Join(home, ".rattle")
}

func TestRattleHomeWinsAndNothingIsFetched(t *testing.T) {
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")

	own, err := filepath.Abs("../ownhome")
	if err != nil {
		t.Fatal(err)
	}

	put(t, "../ownhome/rattle/MODULE.bazel", "module(name = \"rattle\")\n")
	put(t, "../ownhome/rattle/build/rattle", "my own compiler")
	t.Setenv("RATTLE_HOME", own)

	before, err := claims.Toolchain(".")
	if err != nil {
		t.Fatal(err)
	}

	err = fetchToolchain(got.ctx(), got.deps, ".", func() bool { return true }, 0, func(string) {})
	if err != nil || served.ArchiveHits.Load() != 0 {
		t.Fatal(err, served.ArchiveHits.Load())
	}

	mustInstall(t, got)

	if served.ArchiveHits.Load() != 1 ||
		!strings.Contains(got.errs.String(), "builds still use the Rattle in RATTLE_HOME") {
		t.Fatal(served.ArchiveHits.Load(), got.errs)
	}

	after, err := claims.Toolchain(".")
	if err != nil || after != before {
		t.Fatal(before, after, err)
	}
}

func mustInstall(t *testing.T, got *fresh) {
	t.Helper()

	err := toolchainInstall(got.ctx(), got.deps, nil)
	if err != nil {
		t.Fatal(err, got.errs)
	}
}

func TestAnUnbuiltOverrideIsNotReplacedByADownload(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")

	put(t, "../mine/MODULE.bazel", "module(name = \"rattle\")\n")

	raw, err := os.ReadFile("MODULE.bazel")
	if err != nil {
		t.Fatal(err)
	}

	put(t, "MODULE.bazel",
		string(raw)+"\nlocal_path_override(module_name = \"rattle\", path = \"../mine\")\n")

	err = claimsCmd(got.ctx(), got.deps, nil)
	publishOnce(t, got)

	if err == nil || served.ArchiveHits.Load() != 0 {
		t.Fatal(err, served.ArchiveHits.Load(), got.out, got.errs)
	}
}

func TestTwoInstallsAtOnceBothSucceed(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")

	for range 5 {
		root := t.TempDir()

		var group sync.WaitGroup

		for range 2 {
			opts, err := toolchainOptions(got.ctx(), got.deps, ".")
			if err != nil {
				t.Fatal(err)
			}

			opts.Root, opts.Dir, opts.Hub.Notes, opts.Hub.Progress = root, t.TempDir(), nil, nil

			group.Go(func() {
				installErr := toolchain.Install(got.ctx(), &opts)
				if installErr != nil {
					t.Error(installErr)
				}
			})
		}

		group.Wait()
	}
}

func TestOtherBlockersAndTheQuestionComeBeforeTheDownload(t *testing.T) {
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")

	got.deps.stdin = strings.NewReader("n\n")
	got.deps.client.Base = served.Server.URL

	t.Setenv("CI", "")
	t.Setenv("GITHUB_ACTIONS", "")

	err := publishCmd(got.ctx(), got.deps, nil)
	if err == nil || served.ArchiveHits.Load() != 0 ||
		!strings.Contains(got.out.String(), "[y/N]") {
		t.Fatal(err, served.ArchiveHits.Load(), got.out, got.errs)
	}

	err = os.Remove("rattlery.json")
	if err != nil {
		t.Fatal(err)
	}

	publishOnce(t, got)
	t.Setenv("PATH", "")

	err = claimsCmd(got.ctx(), got.deps, nil)
	if err == nil || served.ArchiveHits.Load() != 0 {
		t.Fatal(err, served.ArchiveHits.Load(), got.out, got.errs)
	}
}

func TestRecheckExitsThreeOnABadToolchain(t *testing.T) { //nolint:paralleltest // package state
	code := finish(cmdRecheck, toolchain.ErrVerify, exitRefused)
	if code != exitVerify {
		t.Fatal(code)
	}
}

func TestClaimsGivesUpOnABusyHubSoon(t *testing.T) { //nolint:paralleltest // package retry timing
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")
	served.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, _ *http.Request) {
			resp.WriteHeader(http.StatusServiceUnavailable)
		},
	)

	now, sleep, clock := hub.Now(), hub.Sleep, hub.Now

	var waited time.Duration

	hub.Now = func() time.Time { return now.Add(waited) }
	hub.Sleep = func(_ context.Context, delay time.Duration) bool {
		waited += delay

		return true
	}

	t.Cleanup(func() { hub.Sleep, hub.Now = sleep, clock })

	err := claimsCmd(got.ctx(), got.deps, nil)
	if err == nil || waited > claimsPatience ||
		!strings.Contains(err.Error(), claims.ErrNoToolchain.Error()) {
		t.Fatal(waited, err, got.errs)
	}
}

func TestAnOwnRattleProgramIsKept(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")
	mine := filepath.Join(rattleDir(t), "bin", "rattle")
	put(t, mine, "my own compiler")
	publishOnce(t, got)

	raw, err := os.ReadFile(mine) //nolint:gosec // a test file
	if err != nil || string(raw) != "my own compiler" || served.ArchiveHits.Load() != 1 {
		t.Fatal(string(raw), err, served.ArchiveHits.Load())
	}

	_, err = toolchain.Workspace(rattleDir(t))
	if err != nil {
		t.Fatal(err)
	}

	if first := filepath.SplitList(os.Getenv("PATH")); len(first) == 0 || first[0] == "" {
		t.Fatal(first)
	}
}

func TestTheToolchainPackageAndAnEmptyPath(t *testing.T) {
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")

	dir := t.TempDir()
	put(t, filepath.Join(dir, "rattlery.json"), "{\"name\":\"rattlery/rattle-toolchain\"}")

	if lacksToolchain(dir)() {
		t.Fatal("the toolchain package would download itself")
	}

	mustInstall(t, got)
	t.Setenv("PATH", "")

	// Windows finds no program without an extension, so only PATH itself is checked.
	toolchainOnPath(rattleDir(t))

	if os.Getenv("PATH") != filepath.Join(rattleDir(t), "bin") {
		t.Fatalf("PATH is %q", os.Getenv("PATH"))
	}
}
