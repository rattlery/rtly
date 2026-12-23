package main

import (
	"context"
	"fmt"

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

	deps.put("files", files)
	deps.put("bytes", size)

	amount := fmt.Sprintf("%s, %.1f MiB", fileCount(files), float64(size)/mebibyte)

	if args[0] == cacheClean {
		say.Printf(deps.stdout, "Removed %s from %s\n", amount, dir)

		return nil
	}

	say.Printf(deps.stdout, "%s\n%s\n", dir, amount)

	return nil
}
