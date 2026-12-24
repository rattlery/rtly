package fetch

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

const (
	busyWait  = 2 * time.Second
	cacheWait = 200 * time.Millisecond
	triedFor  = time.Minute
	busyPause = 5 * time.Millisecond
	staleLock = 10 * time.Second
	turnWait  = staleLock + busyWait
)

var failedLately sync.Map //nolint:gochecknoglobals // once in a run, over all clients

func markFailed(what string) { failedLately.Store(what, time.Now()) }

func hasFailed(what string) bool {
	at, _ := failedLately.Load(what)
	when, found := at.(time.Time)

	return found && time.Since(when) < triedFor
}

// Windows refuses to open or replace a file while another process holds it.
func retryBusy(wait time.Duration, attempt func() error) error {
	const sharingViolation = syscall.Errno(32)

	until := time.Now().Add(wait)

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
func readShared(path string) ([]byte, error) { return readWithin(busyWait, path) }

func readWithin(wait time.Duration, path string) ([]byte, error) {
	var data []byte

	err := retryBusy(wait, func() error {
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

func save(path string, data []byte) error { return saveWithin(busyWait, path, data) }

func saveWithin(wait time.Duration, path string, data []byte) error {
	old, err := readWithin(wait, path)
	if err == nil && old != nil && bytes.Equal(old, data) {
		return nil
	}

	return retryBusy(wait, func() error {
		return store(filepath.Dir(path), filepath.Base(path), data)
	})
}

// saveIfSame saves data only if the file still holds seen, so a run never overwrites what another just wrote.
func saveIfSame(wait time.Duration, path string, seen, data []byte) (bool, error) {
	err := os.MkdirAll(filepath.Dir(path), dirPerm)
	if err != nil {
		return false, fmt.Errorf("make %s: %w", filepath.Dir(path), err)
	}

	lockPath := path + ".lock"

	err = awaitLock(wait, lockPath)
	if err != nil {
		return false, fmt.Errorf("lock %s: %w", path, err)
	}

	defer func() { dropLock(wait, lockPath) }()

	now, err := readWithin(wait, path)
	if err != nil || !bytes.Equal(now, seen) {
		return false, err
	}

	return true, saveWithin(wait, path, data)
}

// Locked runs change while no other rtly changes the file at path.
func Locked(path string, change func() error) error {
	err := os.MkdirAll(filepath.Dir(path), dirPerm)
	if err != nil {
		return fmt.Errorf("make %s: %w", filepath.Dir(path), err)
	}

	lockPath := path + ".lock"

	err = awaitLock(busyWait, lockPath)
	if err != nil {
		return fmt.Errorf("lock %s: %w", path, err)
	}

	defer func() { dropLock(busyWait, lockPath) }()

	return change()
}

// Replace writes data in one step, so a run cut short leaves the old file.
func Replace(path string, data []byte) error { return save(path, data) }

// A lock that cannot be removed goes stale.
func dropLock(wait time.Duration, path string) {
	//nolint:errcheck // see above
	_ = retryBusy(wait, func() error { return os.Remove(path) })
}

// awaitLock gives up after wait where no lock can be made, and later while another run has it.
func awaitLock(wait time.Duration, path string) error {
	start := time.Now()

	for {
		err := retryBusy(wait, func() error { return takeLock(path) })
		if err == nil || wait < busyWait || time.Since(start) > turnWait {
			return err
		}

		_, gone := os.Lstat(path)
		if !errors.Is(err, fs.ErrExist) && errors.Is(gone, fs.ErrNotExist) {
			return err
		}
	}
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
