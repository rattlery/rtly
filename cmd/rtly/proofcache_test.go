package main

import (
	"bytes"
	"context"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func room(bytesFree uint64) func(string) (uint64, bool) {
	return func(string) (uint64, bool) { return bytesFree, true }
}

func ranWith(t *testing.T, cache proofCache) []string {
	t.Helper()

	var got []string

	run := cache.runner(func(_ context.Context, _ string, args ...string) error {
		got = args

		return nil
	})

	err := run(context.Background(), ".", "build", "//:a")
	if err != nil {
		t.Fatal(err)
	}

	return got
}

func TestProofCacheSaysTheFirstBuildOnce(t *testing.T) {
	dir := bazelHome(t)
	out := new(bytes.Buffer)

	cache := openProofCache(testEnv(out), out, room(100e9))
	if !slices.Equal(
		ranWith(t, cache),
		[]string{"build", "--disk_cache=" + dir, "//:a"},
	) {
		t.Fatal(ranWith(t, cache))
	}

	has(t, out.String(), "about 15 minutes")
	cache.built()
	out.Reset()
	openProofCache(testEnv(out), out, room(100e9))

	if out.Len() != 0 {
		t.Fatal(out.String())
	}

	t.Setenv("RTLY_CACHE", t.TempDir())

	code, said, errText := runCLI(t, cmdCache, cacheClean)
	if code != exitOK {
		t.Fatal(code, said, errText)
	}

	openProofCache(testEnv(out), out, room(100e9))
	has(t, out.String(), "about 15 minutes")
}

func TestProofCacheIsLeftOutWithOneLine(t *testing.T) { //nolint:paralleltest // sets HOME
	for name, spoil := range map[string]func(t *testing.T, dir string) uint64{
		"full": func(*testing.T, string) uint64 { return 1e9 },
		"unwritable": func(t *testing.T, dir string) uint64 {
			t.Helper()
			put(t, filepath.Join(dir, "cas"), "a file")

			return 100e9
		},
	} {
		t.Run(name, func(t *testing.T) {
			free := spoil(t, bazelHome(t))
			out := new(bytes.Buffer)
			deps := testEnv(out)
			deps.errlog = log.New(out, "", 0)

			cache := openProofCache(deps, out, room(free))
			if !slices.Equal(ranWith(t, cache), []string{"build", "//:a"}) ||
				strings.Count(out.String(), "\n") != 2 {
				t.Fatal(ranWith(t, cache), out.String())
			}

			has(t, out.String(), firstBuild)
		})
	}
}

func TestProofCacheStaysOffWhenTheUserTurnedItOff(t *testing.T) { //nolint:paralleltest // sets HOME
	dir := bazelHome(t)
	put(t, filepath.Join(dir, "..", "..", "..", ".bazelrc"), "common --disk_cache=\n")

	out := new(bytes.Buffer)
	if openProofCache(testEnv(out), out, room(100e9)).dir != "" ||
		strings.Count(out.String(), "\n") != 1 {
		t.Fatal(dir, out.String())
	}

	has(t, out.String(), "about 15 minutes")
}

func TestProofCacheAsksForRoomOnlyForANewToolchain(t *testing.T) {
	dir := bazelHome(t)
	rattle := t.TempDir()
	workspace := filepath.Join(rattle, "rattle")
	put(t, filepath.Join(workspace, "MODULE.bazel"), "module(name = \"rattle\")\n")
	put(t, filepath.Join(workspace, "build", "rattle"), "one")
	t.Setenv("RATTLE_HOME", rattle)

	out := new(bytes.Buffer)
	deps := testEnv(out)
	deps.errlog = log.New(out, "", 0)

	openProofCache(deps, out, room(100e9)).built()
	out.Reset()

	if openProofCache(deps, out, room(1e9)).dir != dir || out.Len() != 0 {
		t.Fatal(out.String())
	}

	put(t, filepath.Join(workspace, "build", "rattle"), "built again")

	if openProofCache(deps, out, room(9e9)).dir != "" {
		t.Fatal(out.String())
	}

	out.Reset()
	openProofCache(deps, out, room(100e9))
	has(t, out.String(), "about 15 minutes")
}
