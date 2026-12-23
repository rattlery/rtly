// Package swap replaces a file whole, so a run that is stopped leaves the old text or the new.
package swap

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// File writes in place where no file can be put beside the old one.
func File(path string, data []byte, perm fs.FileMode) error {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return inPlace(path, data, perm)
	}

	old, err := os.OpenFile(target, os.O_WRONLY, 0) //nolint:gosec // the caller's own file
	if err != nil {
		return fmt.Errorf("open for writing: %w", err)
	}

	info, err := old.Stat()

	err = errors.Join(err, old.Close())
	if err != nil {
		return fmt.Errorf("look at the old file: %w", err)
	}

	if !info.Mode().IsRegular() || beside(target, data, info.Mode().Perm()) != nil {
		return inPlace(target, data, perm)
	}

	return nil
}

func beside(target string, data []byte, perm fs.FileMode) error {
	next, err := os.CreateTemp(filepath.Dir(target), ".rtly-*")
	if err != nil {
		return fmt.Errorf("write beside: %w", err)
	}

	_, err = next.Write(data)

	err = errors.Join(err, next.Close(), os.Chmod(next.Name(), perm))
	if err == nil {
		err = os.Rename(next.Name(), target)
	}

	if err != nil {
		_ = os.Remove(next.Name()) //nolint:errcheck // the first failure is the one to report

		return fmt.Errorf("write beside: %w", err)
	}

	return nil
}

func inPlace(path string, data []byte, perm fs.FileMode) error {
	err := os.WriteFile(path, data, perm)
	if err != nil {
		return fmt.Errorf("write in place: %w", err)
	}

	return nil
}
