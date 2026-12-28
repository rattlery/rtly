package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
)

const standardBytes = 7_000_000_000

// proofCache is the disk cache for one build by rtly run or install, or none when dir is "".
type proofCache struct{ dir, stamp string }

func openProofCache(deps env, out io.Writer, free func(string) (uint64, bool)) proofCache {
	none := proofCache{dir: "", stamp: ""}

	dir := bazel.OwnCacheDir()
	if dir == "" {
		sayLongBuild(out)

		return none
	}

	if !usableCache(deps, dir) {
		sayLongBuild(out)

		return none
	}

	cache := proofCache{dir: dir, stamp: bazel.ProofStamp(dir, toolchainKey())}

	if cache.kept() {
		return cache
	}

	left, known := free(dir)
	if known && left < buildNeeds+standardBytes {
		deps.errlog.Printf(
			"Warning: only %.1f GB free for %s, so this build proves everything again "+
				"and keeps nothing there.",
			float64(left)/gigabyte,
			bazel.CacheShown,
		)
		sayLongBuild(out)

		return none
	}

	say.Printf(out, "%s rtly keeps the proofs of the Rattle standard library in %s "+
		"and reuses them.\n", firstBuild, bazel.CacheShown)

	return cache
}

// usableCache warns when the shared cache in dir is not one to build with.
func usableCache(deps env, dir string) bool {
	err := bazel.Writable(dir)
	if err != nil {
		deps.errlog.Printf("Warning: cannot use %s, so this build proves everything again: %v",
			bazel.CacheShown, err)
	}

	return err == nil
}

func sayLongBuild(out io.Writer) { say.Printf(out, "%s\n", firstBuild) }

func projectProofCache(root string) proofCache {
	dir := bazel.CacheDir()

	_, err := os.Stat(filepath.Join(root, ".rtly", "bazelrc"))
	if err != nil || dir == "" {
		return proofCache{dir: "", stamp: ""}
	}

	return proofCache{dir: dir, stamp: bazel.ProofStamp(dir, toolchainKey())}
}

// buildCache is the cache a build in root fills, and whether it takes the proved standard library.
func buildCache(root string) (proofCache, bool) {
	// A --disk_cache of rtly would win over the rc line of the proved standard library.
	if usesStd(root) {
		return proofCache{dir: "", stamp: ""}, true
	}

	return projectProofCache(root), false
}

func (c proofCache) kept() bool {
	_, err := os.Stat(c.stamp)

	return err == nil
}

func standardKept() bool {
	dir := bazel.OwnCacheDir()

	return dir != "" && proofCache{dir: dir, stamp: bazel.ProofStamp(dir, toolchainKey())}.kept()
}

// toolchainKey changes when a toolchain's compiler is built again.
func toolchainKey() string {
	folder := claims.OwnRattle()
	if folder == "" {
		root, err := toolchain.DefaultRoot()
		if err != nil {
			return ""
		}

		folder, err = toolchain.Workspace(root)
		if err != nil {
			return ""
		}
	}

	info, err := os.Stat(filepath.Join(folder, "build", "rattle"))
	if err != nil {
		return folder
	}

	return fmt.Sprintf("%s %d %d", folder, info.Size(), info.ModTime().UnixNano())
}

func (c proofCache) runner(run claims.Runner) claims.Runner {
	if c.dir == "" {
		return run
	}

	return func(ctx context.Context, root string, args ...string) error {
		return run(
			ctx,
			root,
			slices.Insert(slices.Clone(args), len(args)-1, "--disk_cache="+c.dir)...)
	}
}

// built notes a finished build and keeps the cache within its limit.
func (c proofCache) built() {
	if c.dir == "" {
		return
	}

	_ = os.WriteFile(c.stamp, nil, ownerFile) //nolint:errcheck // only quietens the next run

	bazel.TrimCache(c.dir, bazel.CacheLimit, time.Now())
}
