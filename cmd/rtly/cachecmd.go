package main

import (
	"context"
	"fmt"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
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

	return bazelCache(deps, args[0])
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
