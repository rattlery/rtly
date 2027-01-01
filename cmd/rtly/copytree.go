package main

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sync/errgroup"
)

// Windows takes milliseconds to open a file, so trees are copied and removed many files at once.
const (
	atOnce       = 16
	copyDirPerm  = 0o777
	copyFilePerm = 0o666
)

// copyPackages is os.CopyFS of the folder from, into the folder into.
func copyPackages(into, from string) error {
	root := os.DirFS(from)

	var group errgroup.Group

	group.SetLimit(atOnce)

	walked := fs.WalkDir(root, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		local, err := filepath.Localize(name)
		if err != nil {
			return err //nolint:wrapcheck // worded by the caller
		}

		target := filepath.Join(into, local)

		if entry.Type().IsRegular() {
			group.Go(func() error { return copyFile(target, root, name) })

			return nil
		}

		return copyOther(target, root, name, entry.Type())
	})

	return errors.Join(group.Wait(), walked)
}

func copyOther(target string, root fs.FS, name string, mode fs.FileMode) error {
	if mode == fs.ModeDir {
		return os.MkdirAll(target, copyDirPerm) //nolint:wrapcheck // worded by the caller
	}

	if mode != fs.ModeSymlink {
		return &fs.PathError{Op: "CopyFS", Path: name, Err: fs.ErrInvalid}
	}

	link, err := fs.ReadLink(root, name)
	if err != nil {
		return err //nolint:wrapcheck // worded by the caller
	}

	return os.Symlink(link, target) //nolint:wrapcheck // worded by the caller
}

func copyFile(target string, root fs.FS, name string) error {
	source, err := root.Open(name)
	if err != nil {
		return err //nolint:wrapcheck // worded by the caller
	}

	defer source.Close() //nolint:errcheck // it was only read

	info, err := source.Stat()
	if err != nil {
		return err //nolint:wrapcheck // worded by the caller
	}

	made, err := os.OpenFile( //nolint:gosec // below the folder that the caller made
		target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, copyFilePerm|info.Mode().Perm())
	if err != nil {
		return err //nolint:wrapcheck // worded by the caller
	}

	_, err = io.Copy(made, source)

	return errors.Join(err, made.Close())
}

// removeTree is os.RemoveAll, which has the last word on whatever is left.
func removeTree(dir string) error {
	var group errgroup.Group

	group.SetLimit(atOnce)

	list := func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			group.Go(func() error { return os.Remove(name) })
		}

		return nil
	}

	if dir != "" {
		_ = filepath.WalkDir(dir, list) //nolint:errcheck // what is left is removed below
	}

	_ = group.Wait() //nolint:errcheck // what is left is removed below

	return os.RemoveAll(dir) //nolint:wrapcheck // names the path itself
}
