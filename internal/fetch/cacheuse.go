package fetch

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Only names rtly writes count, since RTLY_CACHE may point at a folder that holds other files.
func ownCacheFile(folder, name string) bool {
	if filepath.Base(filepath.Dir(folder)) == "proof" && strings.Trim(name, "0123456789") == "" {
		return true
	}

	return hexRE.MatchString(name) || strings.HasPrefix(name, ".tmp-")
}

type CacheAction int

const (
	CacheCount CacheAction = iota
	CacheRemove
)

func cacheFolders(dir string) []string {
	folders := []string{dir, filepath.Join(dir, "http")}

	// A missing proof folder holds nothing to count.
	hubs, _ := os.ReadDir(filepath.Join(dir, "proof")) //nolint:errcheck // see above
	for _, one := range hubs {
		if one.IsDir() && hexRE.MatchString(one.Name()) {
			folders = append(folders, filepath.Join(dir, "proof", one.Name()))
		}
	}

	return folders
}

// CacheUse counts what rtly holds in dir, and with CacheRemove deletes it.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func CacheUse(dir string, action CacheAction) (int, int64, error) {
	var (
		files int
		size  int64
	)

	for _, folder := range cacheFolders(dir) {
		entries, readErr := os.ReadDir(folder)
		if errors.Is(readErr, fs.ErrNotExist) {
			continue
		}

		if readErr != nil {
			return files, size, Fail(ErrRefused, "read the cache: "+readErr.Error())
		}

		for _, entry := range entries {
			if !entry.Type().IsRegular() || !ownCacheFile(folder, entry.Name()) {
				continue
			}

			info, statErr := entry.Info()
			if statErr != nil {
				continue
			}

			if action == CacheRemove {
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
