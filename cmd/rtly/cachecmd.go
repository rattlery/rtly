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

func cacheCmd(_ context.Context, deps env, args []string) error {
	dir := fetch.DefaultCacheDir()

	if len(args) != 1 || (args[0] != cacheDir && args[0] != cacheInfo && args[0] != cacheClean) {
		entry, _ := docFor(cmdCache)

		return usageError("cache takes dir, info or clean. Usage: " + entry.usageLine())
	}

	if dir == "" {
		return fetch.Fail(
			fetch.ErrRefused,
			"no cache folder: set RTLY_CACHE",
		) //nolint:wrapcheck // worded by fetch
	}

	deps.put("dir", dir)

	if args[0] == cacheDir {
		say.Printf(deps.stdout, "%s\n", dir)

		return nil
	}

	files, size, err := fetch.CacheUse(dir, args[0] == cacheClean)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	deps.put("files", files)
	deps.put("bytes", size)

	amount := fmt.Sprintf("%d files, %.1f MiB", files, float64(size)/mebibyte)

	if args[0] == cacheClean {
		say.Printf(deps.stdout, "Removed %s from %s\n", amount, dir)

		return nil
	}

	say.Printf(deps.stdout, "%s\n%s\n", dir, amount)

	return nil
}
