// Package projlock lets one rtly at a time change a project folder.
package projlock

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	quiet = time.Second
	pause = 50 * time.Millisecond
	// A file or folder another run is removing refuses to open for a moment.
	tries = 5

	folderPerm = 0o777
	filePerm   = 0o666
)

// Take holds the lock file at path until release, and works without one where none can be made.
func Take(ctx context.Context, path string, waiting func()) (func(), error) {
	none := func() {}

	start, say := time.Now(), sync.OnceFunc(waiting)

	for failed := 0; failed < tries; {
		file, held, err := attempt(path)

		switch {
		case file != nil:
			return func() { remove(file, path) }, nil
		case !held && err != nil:
			failed++
		default:
		}

		if held && time.Since(start) >= quiet {
			say()
		}

		select {
		case <-ctx.Done():
			return none, fmt.Errorf("waiting for another rtly: %w", ctx.Err())
		case <-time.After(pause):
		}
	}

	return none, nil
}

// attempt returns the locked file, or says whether another process holds it.
func attempt(path string) (*os.File, bool, error) {
	_ = os.Mkdir(filepath.Dir(path), folderPerm) //nolint:errcheck // opening tells

	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, filePerm) //nolint:gosec // a fixed name
	if err != nil {
		return nil, false, err //nolint:wrapcheck // never shown
	}

	held, err := tryLock(file)
	if err == nil && current(file, path) {
		return file, false, nil
	}

	_ = file.Close() //nolint:errcheck // nothing was written

	return nil, held, err
}

// current is false when the holder before removed the file after it was opened here.
func current(file *os.File, path string) bool {
	opened, openErr := file.Stat()
	named, nameErr := os.Stat(path)

	return openErr == nil && nameErr == nil && os.SameFile(opened, named)
}

// removeFolder takes the folder with it when the lock file was all it held.
func removeFolder(dir string) {
	info, err := os.Lstat(dir)
	if err == nil && info.IsDir() {
		_ = os.Remove(dir) //nolint:errcheck // not empty
	}
}
