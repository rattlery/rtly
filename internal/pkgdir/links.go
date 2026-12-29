package pkgdir

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
)

// LinkedOnWay reports a link or junction in dir on the way to rel, and looks at nothing behind one.
func LinkedOnWay(dir, rel string) bool {
	at := dir

	for part := range strings.SplitSeq(filepath.ToSlash(rel), "/") {
		at = filepath.Join(at, part)
		if Linked(at) {
			return true
		}
	}

	return false
}

// AnyLink reports a link on the way to .rtly/pkgs or under it, or a folder there that cannot be
// read. No link is followed.
func AnyLink(dir string) bool {
	if LinkedOnWay(dir, ".rtly/pkgs") {
		return true
	}

	found := false
	walk := func(_ string, entry fs.DirEntry, err error) error {
		found = err != nil && !errors.Is(err, fs.ErrNotExist) ||
			entry != nil && entry.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0
		if found {
			return fs.SkipAll
		}

		return nil
	}
	_ = filepath.WalkDir(filepath.Join(dir, ".rtly", "pkgs"), walk) //nolint:errcheck // see walk

	return found
}
