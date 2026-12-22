package fetch

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const (
	busyWait  = 2 * time.Second
	busyPause = 5 * time.Millisecond
	staleLock = 10 * time.Second
)

// Windows refuses to open or replace a file while another process holds it.
func retryBusy(attempt func() error) error {
	const sharingViolation = syscall.Errno(32)

	until := time.Now().Add(busyWait)

	for {
		err := attempt()
		if !errors.Is(err, fs.ErrPermission) && !errors.Is(err, fs.ErrExist) &&
			!errors.Is(err, sharingViolation) || time.Now().After(until) {
			return err
		}

		time.Sleep(busyPause)
	}
}

// readShared returns nil for a file that is not there.
func readShared(path string) ([]byte, error) {
	var data []byte

	err := retryBusy(func() error {
		var err error

		data, err = os.ReadFile(path) //nolint:gosec // a fixed name under rtly's folders

		return err //nolint:wrapcheck // wrapped below
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	return data, nil
}

func save(path string, data []byte) error {
	old, err := readShared(path)
	if err == nil && old != nil && bytes.Equal(old, data) {
		return nil
	}

	return retryBusy(func() error { return store(filepath.Dir(path), filepath.Base(path), data) })
}

// swap saves data only if the file still holds seen, so a run never overwrites what another just wrote.
func swap(path string, seen, data []byte) (bool, error) {
	err := os.MkdirAll(filepath.Dir(path), dirPerm)
	if err != nil {
		return false, fmt.Errorf("make %s: %w", filepath.Dir(path), err)
	}

	lockPath := path + ".lock"

	err = retryBusy(func() error { return takeLock(lockPath) })
	if err != nil {
		return false, fmt.Errorf("lock %s: %w", path, err)
	}

	defer func() { dropLock(lockPath) }()

	now, err := readShared(path)
	if err != nil || !bytes.Equal(now, seen) {
		return false, err
	}

	return true, save(path, data)
}

// A lock that cannot be removed goes stale.
func dropLock(path string) {
	//nolint:errcheck // see above
	_ = retryBusy(func() error { return os.Remove(path) })
}

// The lock covers local file work only, so an old one was left by a killed run.
func takeLock(path string) error {
	info, err := os.Stat(path)
	if err == nil && time.Since(info.ModTime()) > staleLock {
		_ = os.Remove(path) //nolint:errcheck // the open below reports it
	}

	const flags = os.O_WRONLY | os.O_CREATE | os.O_EXCL

	file, err := os.OpenFile(path, flags, filePerm) //nolint:gosec // a fixed name under .rtly
	if err != nil {
		return err //nolint:wrapcheck // the caller wraps it
	}

	return file.Close() //nolint:wrapcheck // the caller wraps it
}
