//go:build !windows

package projlock

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

func remove(file *os.File, path string) {
	_ = os.Remove(path) //nolint:errcheck // the next run reuses it
	_ = file.Close()    //nolint:errcheck // closing drops the lock

	removeFolder(filepath.Dir(path))
}

func vanishing(string, error) bool { return false }

func tryLock(file *os.File) (bool, error) {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)

	return errors.Is(err, syscall.EWOULDBLOCK), err
}
