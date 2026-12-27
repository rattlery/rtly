package pack

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing/fstest"
	"time"
)

var (
	//nolint:gochecknoglobals // fixed table
	LicenceFiles = []string{"LICENSE", "LICENSE.md", "LICENSE.txt", "COPYING"}
	SplitLicence = regexp.MustCompile(
		`^(?i:licen[cs]e)[-_.](?i:(apache|mit|bsd|mpl|isc))(?i:[-_.0-9a-z]*)$`,
	)
)

func isLicence(name string) bool {
	return slices.Contains(LicenceFiles, name) || SplitLicence.MatchString(name)
}

// LicenceNames lists the licence files at the top of a folder.
func LicenceNames(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var names []string

	for _, entry := range entries {
		if entry.Type().IsRegular() && isLicence(entry.Name()) {
			names = append(names, entry.Name())
		}
	}

	return names
}

// Spot is a folder in its repository: Sub is empty at the root.
type Spot struct{ Root, Sub string }

// Place finds the repository a folder is in.
func Place(dir string) Spot {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Spot{dir, ""}
	}

	for root := abs; ; root = filepath.Dir(root) {
		_, err = os.Lstat(filepath.Join(root, ".git"))
		if err == nil {
			rel, relErr := filepath.Rel(root, abs)
			if relErr != nil || rel == "." {
				break
			}

			return Spot{root, filepath.ToSlash(rel)}
		}

		if filepath.Dir(root) == root {
			break
		}
	}

	return Spot{abs, ""}
}

type lender func(dir string, files []File) ([]File, fstest.MapFS, error)

func asTheyAre(_ string, files []File) ([]File, fstest.MapFS, error) {
	return files, fstest.MapFS{}, nil
}

// withLicences adds the repository's licence files to a package below its root that ships none.
func withLicences(dir string, files []File) ([]File, fstest.MapFS, error) {
	spot := Place(dir)
	own := slices.ContainsFunc(files, func(file File) bool { return isLicence(file.Path) })

	added := fstest.MapFS{}
	if spot.Sub == "" || own {
		return files, added, nil
	}

	files = slices.Clone(files)

	for _, name := range LicenceNames(spot.Root) {
		from := filepath.Join(spot.Root, name)

		raw, err := os.ReadFile(from) //nolint:gosec // the repository's licence
		if err != nil {
			return nil, nil, fmt.Errorf("read %s: %w", name, err)
		}

		added[name] = &fstest.MapFile{Data: raw, Mode: 0, ModTime: time.Time{}, Sys: nil}
		files = append(files, File{Path: name, Size: int64(len(raw))})
	}

	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })

	return files, added, nil
}

func byName(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) }

// overlay puts the files of over, all at the top, in place of or beside those of the folder.
func overlay(entries []fs.DirEntry, over fstest.MapFS) ([]fs.DirEntry, error) {
	entries = slices.DeleteFunc(entries, func(entry fs.DirEntry) bool {
		return over[entry.Name()] != nil
	})

	added, err := over.ReadDir(".")
	if err != nil {
		return nil, fmt.Errorf("read added files: %w", err)
	}

	entries = append(entries, added...)
	slices.SortFunc(entries, byName)

	return entries, nil
}
