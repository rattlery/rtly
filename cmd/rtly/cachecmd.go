package main

import (
	"context"
	"fmt"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/progress"
	"github.com/rattlery/rtly/internal/say"
)

const (
	cacheDir   = "dir"
	cacheInfo  = "info"
	cacheClean = "clean"
	mebibyte   = 1 << 20
)

func fileCount(files int) string {
	if files == 1 {
		return "1 file"
	}

	return fmt.Sprintf("%d files", files)
}

func sayBuilt(deps env, line string, built runBuilds) {
	if built.files > 0 {
		say.Printf(deps.stdout, line, fileCount(built.files), built.folder)
	}
}

func cacheCmd(_ context.Context, deps env, args []string) error {
	dir := fetch.DefaultCacheDir()

	if len(args) == 0 {
		args = []string{cacheInfo}
	}

	if args[0] != cacheDir && args[0] != cacheInfo && args[0] != cacheClean {
		entry, _ := docFor(cmdCache)

		return usageError("cache takes dir, info or clean. Usage: " + entry.usageLine())
	}

	if dir == "" {
		return fetch.Fail( //nolint:wrapcheck // Fail words the refusal for the user
			fetch.ErrRefused,
			"no cache folder: set RTLY_CACHE",
		)
	}

	deps.put("dir", dir)

	if args[0] == cacheDir {
		say.Printf(deps.stdout, "%s\n", dir)

		return nil
	}

	use := fetch.CacheCount
	if args[0] == cacheClean {
		use = fetch.CacheRemove
	}

	files, size, err := fetch.CacheUse(dir, use)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	built, err := builtPrograms(use)
	if err != nil {
		return err
	}

	files, size = files+built.files, size+built.size

	deps.put("files", files)
	deps.put("bytes", size)

	sayCache(
		deps,
		args[0],
		dir,
		fmt.Sprintf("%s, %.1f MiB", fileCount(files), float64(size)/mebibyte),
		built,
	)

	return allBazelCaches(deps, args[0])
}

// allBazelCaches covers what Bazel reads: rtly's disk cache and the proved standard library.
func allBazelCaches(deps env, action string) error {
	err := bazelCache(deps, action)
	if err != nil {
		return err
	}

	return stdCache(deps, action)
}

func stdCache(deps env, action string) error {
	dir := bazel.StdDir("")
	if dir == "" {
		return nil
	}

	size := bytesIn(dir)
	if size == 0 {
		return nil
	}

	deps.put("stdDir", dir)
	deps.put("stdBytes", size)

	if action != cacheClean {
		say.Printf(
			deps.stdout,
			"%s\n%s of standard library and the builds that used it. "+
				"Rattlery built and checked the library on its own builder with Anthropic's compiler.\n",
			dir,
			progress.Size(size),
		)

		return nil
	}

	done, err := lockedStd(deps, removeAllStd)
	if err != nil || !done {
		return err
	}

	say.Printf(
		deps.stdout,
		"Removed %s of standard library, shared by every project, and the builds "+
			"that used it from %s\n",
		progress.Size(size),
		dir,
	)

	return nil
}

// bazelCache shows or empties the disk cache add and fetch share between projects.
func bazelCache(deps env, action string) error {
	dir := bazel.CacheDir()
	if dir == "" {
		return nil
	}

	usage := bazel.CacheUse(dir)

	if action == cacheClean {
		var err error

		usage, err = bazel.ClearCache(dir)
		if err != nil {
			return fetch.Fail( //nolint:wrapcheck // Fail words the refusal for the user
				fetch.ErrRefused,
				err.Error(),
			)
		}
	}

	if usage.Files == 0 {
		return nil
	}

	deps.put("bazelDir", dir)
	deps.put("bazelFiles", usage.Files)
	deps.put("bazelBytes", usage.Bytes)

	amount := fmt.Sprintf("%s, %.1f MiB", fileCount(usage.Files), float64(usage.Bytes)/mebibyte)

	if action == cacheClean {
		say.Printf(deps.stdout, "Removed %s from %s\n", amount, dir)
	} else {
		say.Printf(deps.stdout, "%s\n%s of Bazel builds and proofs\n", dir, amount)
	}

	return nil
}

func sayCache(deps env, action, dir, amount string, built runBuilds) {
	if action == cacheClean {
		say.Printf(deps.stdout, "Removed %s from %s\n", amount, dir)
		sayBuilt(deps, "Programs rtly run built: %s, removed from %s\n", built)

		return
	}

	say.Printf(deps.stdout, "%s\n%s\n", dir, amount)
	sayBuilt(deps, "Programs rtly run built: %s, in %s\n", built)
}
