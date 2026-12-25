package fetch

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"

	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pkgdir"
)

// PruneInstalled deletes the folders of versions the lock left, and gives the ones it keeps
// because it cannot tell that every file there is the logged archive's own.
func (c *Client) PruneInstalled(
	ctx context.Context, dir string, old, now []lock.Package,
) []string {
	var kept []string

	for _, pkg := range old {
		if slices.ContainsFunc(now, func(row lock.Package) bool {
			return row.Name == pkg.Name && row.Version == pkg.Version
		}) {
			continue
		}

		owner, name := lock.SplitName(pkg.Name)
		rel := path.Join(owner, name, pkg.Version)
		folder := filepath.Join(dir, ".rtly", "pkgs", filepath.FromSlash(rel))

		_, err := os.Lstat(folder)
		if err != nil {
			continue
		}

		spec, hexSum, err := lockedSum(&pkg)
		if err != nil || linkedBelow(dir, rel) || !c.removable(Extra(ctx), folder, spec, hexSum) ||
			pkgdir.Remove(dir, owner, name, pkg.Version) != nil {
			kept = append(kept, filepath.ToSlash(folder))

			continue
		}

		for up := path.Dir(rel); up != "."; up = path.Dir(up) {
			_ = os.Remove(filepath.Join(dir, ".rtly", "pkgs", up)) //nolint:errcheck // not empty
		}
	}

	return kept
}

// removable also takes a folder whose rtly.lock row named another sha256 than the hub has.
func (c *Client) removable(ctx context.Context, folder string, spec Spec, hexSum string) bool {
	if c.unchanged(ctx, folder, hexSum) {
		return true
	}

	row, err := c.takeRow(ctx, spec)

	return err == nil && c.unchanged(ctx, folder, row.SHA256)
}

// unchanged takes the logged archive from the cache, or else the hub, to compare with.
func (c *Client) unchanged(ctx context.Context, folder, hexSum string) bool {
	data, err := c.download(ctx, hexSum, 0)

	return err == nil && asUnpacked(folder, data)
}

func linkedBelow(dir, rel string) bool {
	for ; rel != "."; rel = path.Dir(rel) {
		if pkgdir.Linked(filepath.Join(dir, ".rtly", "pkgs", filepath.FromSlash(rel))) {
			return true
		}
	}

	return false
}

// asUnpacked reports whether folder holds nothing but unchanged files of the archive.
func asUnpacked(folder string, data []byte) bool {
	kept, err := archived(data)
	if err != nil {
		return false
	}

	err = fs.WalkDir(os.DirFS(folder), ".", func(name string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case entry.IsDir() && (name == "." || kept.dirs[name]):
			return nil
		case !entry.Type().IsRegular():
			return errChanged
		}

		full := filepath.Join(folder, filepath.FromSlash(name))

		have, err := os.ReadFile(full) //nolint:gosec // installed files
		if want, found := kept.files[name]; err != nil || !found || !bytes.Equal(have, want) {
			return errChanged
		}

		return nil
	})

	return err == nil
}

var errChanged = errors.New("changed since it was unpacked")

type archiveFiles struct {
	files map[string][]byte
	dirs  map[string]bool
}

func archived(data []byte) (archiveFiles, error) {
	var none archiveFiles

	tarBytes, err := plain(data, MaxArchive)
	if err != nil || len(tarBytes) == 0 {
		return none, errChanged
	}

	out := archiveFiles{files: map[string][]byte{}, dirs: map[string]bool{}}
	reader := tar.NewReader(bytes.NewReader(tarBytes))

	for {
		hdr, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}

		if err != nil {
			return none, fmt.Errorf("read archive: %w", err)
		}

		name := path.Clean(hdr.Name)

		out.files[name], err = io.ReadAll(reader)
		if err != nil {
			return none, fmt.Errorf("read archive: %w", err)
		}

		for up := path.Dir(name); up != "."; up = path.Dir(up) {
			out.dirs[up] = true
		}
	}
}

// PruneVendor removes the vendored archives no row of keep names, and says how many.
func PruneVendor(dir string, keep []lock.Package) (int, error) {
	folder := filepath.Join(dir, VendorPath)

	found, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}

	if err != nil {
		return 0, fmt.Errorf("read %s: %w", VendorPath, err)
	}

	wanted := map[string]bool{}
	for _, pkg := range keep {
		wanted[normHex(pkg.SHA256)] = true
	}

	gone := 0

	for _, entry := range found {
		if !hexRE.MatchString(entry.Name()) || wanted[entry.Name()] {
			continue
		}

		err = os.Remove(filepath.Join(folder, entry.Name()))
		if err != nil {
			return gone, fmt.Errorf("remove from %s: %w", VendorPath, err)
		}

		gone++
	}

	return gone, nil
}
