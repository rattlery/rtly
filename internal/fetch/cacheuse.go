package fetch

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Only names rtly writes count, since RTLY_CACHE may point at a folder that holds other files.
func ownCacheFile(name string) bool {
	return hexRE.MatchString(name) || strings.HasPrefix(name, ".tmp-")
}

// CacheUse counts what rtly holds in dir, and removes it when remove is set.
func CacheUse(dir string, remove bool) (files int, size int64, err error) {
	for _, sub := range []string{"", "http"} {
		folder := filepath.Join(dir, sub)

		entries, readErr := os.ReadDir(folder)
		if errors.Is(readErr, fs.ErrNotExist) {
			continue
		}

		if readErr != nil {
			return files, size, Fail(ErrRefused, "read the cache: "+readErr.Error())
		}

		for _, entry := range entries {
			if !entry.Type().IsRegular() || !ownCacheFile(entry.Name()) {
				continue
			}

			info, statErr := entry.Info()
			if statErr != nil {
				continue
			}

			if remove {
				rmErr := os.Remove(filepath.Join(folder, entry.Name()))
				if rmErr != nil {
					return files, size, Fail(ErrRefused, "clean the cache: "+rmErr.Error())
				}
			}

			files++
			size += info.Size()
		}
	}

	return files, size, nil
}
