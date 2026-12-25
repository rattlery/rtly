package main

import (
	"context"
	"io"
	"os"
	"slices"
	"time"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
)

const (
	standardBytes = 7_000_000_000
	// A cache this big holds a standard library, so a build adds little to it.
	warmBytes = 5 << 30
	warmRoom  = 8_000_000_000
)

// proofCache is the disk cache for one build by rtly run, install or claims, or none when dir is "".
type proofCache struct{ dir, stamp string }

func openProofCache(deps env, out io.Writer, free func(string) (uint64, bool)) proofCache {
	none := proofCache{dir: "", stamp: ""}

	dir := bazel.OwnCacheDir()
	if dir == "" {
		return none
	}

	err := bazel.Writable(dir)
	if err != nil {
		deps.errlog.Printf("Warning: cannot use %s, so this build proves everything again: %v",
			bazel.CacheShown, err)

		return none
	}

	room := uint64(buildNeeds + standardBytes)
	if bazel.CacheUse(dir).Bytes >= warmBytes {
		room = warmRoom
	}

	left, known := free(dir)
	if known && left < room {
		deps.errlog.Printf(
			"Warning: only %.1f GB free for %s, so this build proves everything again "+
				"and keeps nothing there.",
			float64(left)/gigabyte,
			bazel.CacheShown,
		)

		return none
	}

	cache := proofCache{dir: dir, stamp: bazel.ProofStamp(dir, toolchainFolder())}

	_, err = os.Stat(cache.stamp)
	if err != nil {
		say.Printf(out, "The first build with a toolchain proves the Rattle standard library: "+
			"about 10 minutes and 15 GB of disk. rtly run, install and claims keep it in %s "+
			"and reuse it.\n", bazel.CacheShown)
	}

	return cache
}

func toolchainFolder() string {
	own := claims.OwnRattle()
	if own != "" {
		return own
	}

	root, err := toolchain.DefaultRoot()
	if err != nil {
		return ""
	}

	folder, err := toolchain.Workspace(root)
	if err != nil {
		return ""
	}

	return folder
}

func (c proofCache) runner(run claims.Runner) claims.Runner {
	if c.dir == "" {
		return run
	}

	return func(ctx context.Context, root string, args ...string) error {
		// Bazel otherwise leaves what a cache hit built inside the cache, where claims cannot read
		// a proof's axioms.
		return run(ctx, root, slices.Insert(slices.Clone(args), len(args)-1,
			"--disk_cache="+c.dir, "--remote_download_outputs=all")...)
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

func gatherShared(ctx context.Context, deps env, out io.Writer, dir string) (claims.Report, error) {
	var cache proofCache
	if claims.ProvesWithBazel(dir) {
		cache = openProofCache(deps, out, freeBytes)
	}

	got, err := claims.GatherWith(ctx, dir, cache.runner(claims.ExecBazel))
	if err != nil {
		return got, err //nolint:wrapcheck // the claims error is already worded for the user
	}

	cache.built()

	return got, nil
}
