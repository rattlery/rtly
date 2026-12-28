package pack

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Changed names the files of dir that differ from what r was packed from. It starts git only
// when a name the packing never met shows up.
func (r *Result) Changed(dir string) []string {
	dir = target(dir)

	out := r.edited(dir)
	if r.differs(dir, ManifestFile, r.read) {
		out = append(out, ManifestFile)
	}

	if unmet := r.unmet(dir); len(unmet) > 0 {
		files, _, err := NewListing(dir).walk()
		if err == nil {
			for _, file := range files {
				if slices.Contains(unmet, file.Path) {
					out = append(out, file.Path)
				}
			}
		}
	}

	slices.Sort(out)

	return out
}

// edited names the files in the archive that are gone or hold something else now.
func (r *Result) edited(dir string) []string {
	zip, err := gzip.NewReader(bytes.NewReader(r.Archive))
	if err != nil {
		return nil
	}

	var out []string

	for entries := tar.NewReader(zip); ; {
		head, err := entries.Next()
		if err != nil {
			return out
		}

		if head.Typeflag != tar.TypeReg || head.Name == ManifestFile {
			continue
		}

		if !filepath.IsLocal(filepath.FromSlash(head.Name)) {
			out = append(out, head.Name)

			continue
		}

		packed, err := io.ReadAll(entries)
		if err != nil {
			return out
		}

		if r.differs(dir, head.Name, packed) {
			out = append(out, head.Name)
		}
	}
}

func (r *Result) differs(dir, name string, packed []byte) bool {
	full := filepath.Join(dir, filepath.FromSlash(name))
	now, err := os.ReadFile(full) //nolint:gosec // the project
	// A licence taken from the repository is not in the folder.
	if errors.Is(err, fs.ErrNotExist) && r.Borrowed && isLicence(name) {
		return false
	}

	return err != nil || !bytes.Equal(now, packed)
}

func (r *Result) unmet(dir string) []string {
	met := map[string]bool{ManifestFile: true, launcher: true, userRC: true, lockFile: true}
	for _, name := range r.seen {
		met[name] = true
	}

	var out []string

	root := filepath.Clean(dir) + string(filepath.Separator)
	visit := func(full string, entry fs.DirEntry, err error) error {
		rel, relErr := filepath.Rel(root, full)
		if err != nil || relErr != nil || rel == "." {
			return nil //nolint:nilerr // what cannot be read now is left to the next run
		}

		slash := filepath.ToSlash(rel)

		switch {
		case strings.HasPrefix(entry.Name(), ".") && entry.IsDir():
			return filepath.SkipDir
		case entry.IsDir(), hidden(slash), met[slash], bazelLink(full, entry):
		default:
			out = append(out, slash)
		}

		return nil
	}

	_ = filepath.WalkDir(root, visit) //nolint:errcheck // visit never fails

	return out
}
