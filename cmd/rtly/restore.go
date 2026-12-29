package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pkgdir"
	"github.com/rattlery/rtly/internal/swap"
)

// restorePackages puts back the package folders only, so nothing else below pkgs is touched.
func (p projectCopy) restorePackages() error {
	now, then := os.DirFS(packagesDir), os.DirFS(p.dir)
	folders := slices.Concat(packageFolders(now), packageFolders(then))
	slices.Sort(folders)
	folders = slices.Compact(folders)

	failed := make([]error, 0, len(folders))

	for _, pkg := range folders {
		failed = append(failed, p.restorePackage(pkg))

		owner, _ := lock.SplitName(pkg)
		for dir := owner; dir != "."; dir = path.Dir(dir) {
			folder := filepath.Join(packagesDir, dir)
			_ = os.Remove(folder) //nolint:errcheck // only when it is empty
		}
	}

	if !p.packages && !pkgdir.Linked(packagesDir) {
		_ = os.Remove(packagesDir) //nolint:errcheck // only when it is empty
	}

	return errors.Join(failed...)
}

func (p projectCopy) restorePackage(pkg string) error {
	parts := strings.Split(pkg, "/")

	// A link on the way down would take the writes outside the project.
	for i := 1; i < len(parts); i++ {
		above := filepath.Join(parts[:i]...)

		now, err := os.Lstat(filepath.Join(packagesDir, above))
		then, gone := os.Lstat(filepath.Join(p.dir, above))

		if err == nil && isLink(now) && (gone != nil || !isLink(then)) {
			err = os.Remove(filepath.Join(packagesDir, above))
			if err != nil {
				return fmt.Errorf("put back %s: %w", pkg, err)
			}
		}
	}

	_, gone := os.Lstat(filepath.Join(p.dir, pkg))
	if gone == nil {
		err := os.MkdirAll(filepath.Join(packagesDir, path.Dir(pkg)), newDirPerm)
		if err != nil {
			return fmt.Errorf("put back %s: %w", pkg, err)
		}
	}

	return mirror(filepath.Join(p.dir, pkg), filepath.Join(packagesDir, pkg))
}

func isLink(info fs.FileInfo) bool { return info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 }

// mirror makes live what saved is, and writes only what differs.
func mirror(saved, live string) error {
	then, err := os.Lstat(saved)
	if errors.Is(err, fs.ErrNotExist) {
		return os.RemoveAll(live) //nolint:wrapcheck // names the file itself
	}

	if err != nil {
		return err //nolint:wrapcheck // names the file itself
	}

	// Nil where nothing is there yet.
	now, _ := os.Lstat(live) //nolint:errcheck // whatever hides it fails the write below

	switch {
	case isLink(then):
		return mirrorLink(saved, live, now)
	case then.IsDir():
		return mirrorFolder(saved, live, now)
	default:
		return mirrorFile(saved, live, then.Mode().Perm(), now)
	}
}

func mirrorLink(saved, live string, now fs.FileInfo) error {
	want, err := os.Readlink(saved)
	if err != nil {
		return err //nolint:wrapcheck // names the file itself
	}

	if now != nil && isLink(now) {
		got, readErr := os.Readlink(live)
		if readErr == nil && got == want {
			return nil
		}
	}

	return swapIn(live, func() error { return os.Symlink(want, live) })
}

func mirrorFolder(saved, live string, now fs.FileInfo) error {
	var err error

	if now == nil || !now.IsDir() {
		err = swapIn(live, func() error { return os.Mkdir(live, newDirPerm) })
	}

	if err != nil {
		return err
	}

	then, err := os.ReadDir(saved)
	if err != nil {
		return err //nolint:wrapcheck // names the file itself
	}

	kept, err := os.ReadDir(live)
	if err != nil {
		return err //nolint:wrapcheck // names the file itself
	}

	var names []string
	for _, entry := range slices.Concat(then, kept) {
		names = append(names, entry.Name())
	}

	slices.Sort(names)

	var failed []error
	for _, name := range slices.Compact(names) {
		failed = append(failed, mirror(filepath.Join(saved, name), filepath.Join(live, name)))
	}

	return errors.Join(failed...)
}

func mirrorFile(saved, live string, perm fs.FileMode, now fs.FileInfo) error {
	want, err := os.ReadFile(saved) //nolint:gosec // the copy rtly made
	if err != nil {
		return err //nolint:wrapcheck // names the file itself
	}

	write := func() error { return swap.File(live, want, perm) }

	if now == nil || !now.Mode().IsRegular() {
		return swapIn(live, write)
	}

	got, err := swap.Read(live)
	if err == nil && bytes.Equal(got, want) {
		return nil
	}

	return write()
}

// swapIn puts something of another kind at live, and keeps the old until the new one is there.
func swapIn(live string, create func() error) error {
	aside := live + ".rtly-old-" + rand.Text()

	err := os.Rename(live, aside)
	if errors.Is(err, fs.ErrNotExist) {
		return create()
	}

	if err != nil {
		return err //nolint:wrapcheck // names the file itself
	}

	err = create()
	if err != nil {
		return errors.Join(err, os.Rename(aside, live))
	}

	return os.RemoveAll(aside) //nolint:wrapcheck // names the file itself
}

func packageFolders(pkgs fs.FS) []string {
	var found []string

	visit := func(dir string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() || !lock.VersionRE.MatchString(path.Base(dir)) {
			return nil //nolint:nilerr // an unreadable folder holds no package
		}

		if pkg := path.Dir(dir); !slices.Contains(found, pkg) {
			_, _, bad := manifest.ParseName(pkg)
			if bad == nil {
				found = append(found, pkg)
			}
		}

		return fs.SkipDir
	}

	_ = fs.WalkDir(pkgs, ".", visit) //nolint:errcheck // visit never fails

	return found
}
