// Package swap replaces a file whole, so a run that is stopped leaves the old text or the new.
package swap

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

// FilePerm and DirPerm are for what holds no secret, so the umask decides.
const (
	FilePerm fs.FileMode = 0o666
	DirPerm  fs.FileMode = 0o777
	copyPerm fs.FileMode = 0o600
)

// What Windows answers while another program has the file open.
const (
	errDenied = syscall.Errno(5)
	errInUse  = syscall.Errno(32)

	patience  = 2 * time.Second
	scanTime  = 10 * time.Second
	briefly   = 250 * time.Millisecond
	longPause = 50 * time.Millisecond
)

// Retry is do, tried again while another program holds what it works on.
func Retry(do func() error) error {
	return retryFor(patience, do)
}

// RetryProgram waits longer than Retry, since a virus scanner reads a new program for seconds.
func RetryProgram(do func() error) error {
	err := retryFor(scanTime, do)
	if held(err) {
		return fmt.Errorf("%w (another program, such as a virus scanner, still holds the file: "+
			"try again in a moment)", err)
	}

	return err
}

// MoveProgram renames a program with RetryProgram.
func MoveProgram(from, to string) error {
	return RetryProgram(func() error { return os.Rename(from, to) })
}

func retryFor(limit time.Duration, do func() error) error {
	start := time.Now()

	for pause := time.Millisecond; ; pause = min(pause+pause, longPause) {
		err := do()
		if !held(err) || time.Since(start) > limit {
			return err
		}

		time.Sleep(pause)
	}
}

// Rename is os.Rename, tried again while another program has the target open.
func Rename(from, to string) error {
	err := Tracked(to, func() error {
		return Retry(func() error { return os.Rename(from, to) })
	})
	if err == nil {
		Replaced(to)
	}

	return err
}

// Replaced is told of each file that was swapped in.
var Replaced = func(string) {} //nolint:gochecknoglobals // a test stops a run here

// Read is os.ReadFile, tried again while another program replaces the file.
func Read(path string) ([]byte, error) {
	var data []byte

	err := Retry(func() error {
		var readErr error

		data, readErr = os.ReadFile(path) //nolint:gosec // the caller's own file

		return readErr //nolint:wrapcheck // worded by the caller
	})

	return data, err
}

// HeldByAnother reports whether err says that another program has the file open.
func HeldByAnother(err error) bool {
	return held(err)
}

func held(err error) bool {
	return runtime.GOOS == "windows" &&
		(errors.Is(err, errDenied) || errors.Is(err, errInUse))
}

// Temp is os.CreateTemp with a mode that the umask narrows.
func Temp(dir, prefix string, perm fs.FileMode) (*os.File, error) {
	name := filepath.Join(dir, prefix+rand.Text())
	flags := os.O_RDWR | os.O_CREATE | os.O_EXCL

	file, err := os.OpenFile(name, flags, perm) //nolint:gosec // a random name in the given folder
	if err != nil {
		return nil, fmt.Errorf("create a temporary file: %w", err)
	}

	return file, nil
}

// File writes in place where no file can be put beside the old one.
func File(path string, data []byte, perm fs.FileMode) error {
	return Tracked(path, func() error { return writeThrough(path, data, perm) })
}

func writeThrough(path string, data []byte, perm fs.FileMode) error {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		_, missing := os.Lstat(path)
		if errors.Is(missing, os.ErrNotExist) {
			return replace(path, data, perm, nil)
		}

		return inPlace(path, data, perm)
	}

	var info fs.FileInfo

	err = Retry(func() error {
		old, openErr := os.OpenFile(target, os.O_WRONLY, 0)
		if openErr != nil {
			return fmt.Errorf("open for writing: %w", openErr)
		}

		var statErr error

		info, statErr = old.Stat()

		return errors.Join(statErr, old.Close())
	})
	if err != nil {
		return fmt.Errorf("look at the old file: %w", err)
	}

	if !info.Mode().IsRegular() {
		return inPlace(target, data, perm)
	}

	// A file made beside would belong to whoever writes it, such as root under sudo.
	if ownedByAnother(info) {
		return guarded(target, data, func() error { return inPlace(target, data, perm) })
	}

	mode := info.Mode().Perm()

	return replace(target, data, perm, &mode)
}

func replace(target string, data []byte, perm fs.FileMode, keep *fs.FileMode) error {
	if beside(target, data, perm, keep) == nil {
		return nil
	}

	return guarded(target, data, func() error { return inPlace(target, data, perm) })
}

var ownedByAnother = otherOwner //nolint:gochecknoglobals // replaced by a test

var errReadBack = errors.New("it does not read back as written")

// guarded keeps a copy of the old file beside it until the new one reads back whole.
func guarded(path string, data []byte, write func() error) error {
	old, err := Read(path)
	if errors.Is(err, fs.ErrNotExist) {
		return write()
	}

	if err != nil {
		return fmt.Errorf("read the old file: %w", err)
	}

	copied, err := copyBeside(path, old)
	if err != nil {
		return write()
	}

	err = write()
	if err == nil {
		var now []byte

		now, err = Read(path)
		if err == nil && !bytes.Equal(now, data) {
			err = errReadBack
		}
	}

	if err != nil {
		return fmt.Errorf("%w: the old file is kept at %s", err, copied)
	}

	_ = os.Remove(copied) //nolint:errcheck // a spare copy of what was replaced

	return nil
}

// copyBeside is private to the user, since a config can hold tokens.
func copyBeside(path string, data []byte) (string, error) {
	file, err := Temp(filepath.Dir(path), filepath.Base(path)+".rtly-old-", copyPerm)
	if err != nil {
		return "", err
	}

	_, err = file.Write(data)

	err = errors.Join(err, file.Close())
	if err != nil {
		_ = os.Remove(file.Name()) //nolint:errcheck // the first failure is the one to report

		return "", fmt.Errorf("copy the old file: %w", err)
	}

	return file.Name(), nil
}

func beside(target string, data []byte, perm fs.FileMode, keep *fs.FileMode) error {
	next, err := Temp(filepath.Dir(target), ".rtly-", perm)
	if err != nil {
		return fmt.Errorf("write beside: %w", err)
	}

	_, err = next.Write(data)

	err = errors.Join(err, next.Close())
	if err == nil && keep != nil {
		err = os.Chmod(next.Name(), *keep)
	}

	if err == nil {
		// An editor on Windows may hold the file for as long as it is open.
		err = retryFor(briefly, func() error { return os.Rename(next.Name(), target) })
	}

	if err == nil {
		Replaced(target)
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
