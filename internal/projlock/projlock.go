// Package projlock lets one rtly at a time change a project folder.
package projlock

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

var (
	quiet    = 3 * time.Second  //nolint:gochecknoglobals // tests shorten it
	again    = time.Minute      //nolint:gochecknoglobals // tests shorten it
	patience = 10 * time.Second //nolint:gochecknoglobals // tests shorten it
)

var signature = regexp.MustCompile(`^(rtly [a-z-]+) (\d+)\n`)

const (
	maxSignature = 64
	pause        = 50 * time.Millisecond
	// A file or folder another run is removing refuses to open for a moment.
	tries = 5

	folderPerm = 0o777
	filePerm   = 0o666
)

// Take holds the lock file at path until release, and works without one where none can be made.
func Take(
	ctx context.Context, path, command string, waiting func(holder string),
) (func(), error) {
	none := func() {}

	turn := attempts{reached: time.Now(), failed: 0}
	next := turn.reached.Add(quiet)

	for turn.failed < tries {
		file, held, err := attempt(path)
		if file != nil {
			sign(file, path, command)

			return func() { remove(file, path) }, nil
		}

		turn.count(path, held, err)

		if turn.failed == 0 && !time.Now().Before(next) {
			waiting(holder(path))

			next = time.Now().Add(again)
		}

		select {
		case <-ctx.Done():
			return none, fmt.Errorf("waiting for another rtly: %w", ctx.Err())
		case <-time.After(pause):
		}
	}

	return none, nil
}

// Try takes the lock only when no other run holds it, and names that run when one does.
func Try(path, command string) (release func(), busy string) { //nolint:nonamedreturns // gocritic
	none := func() {}
	turn := attempts{reached: time.Now(), failed: 0}

	for turn.failed < tries {
		file, held, err := attempt(path)
		if file != nil {
			sign(file, path, command)

			return func() { remove(file, path) }, ""
		}

		if held {
			return none, holder(path)
		}

		turn.count(path, held, err)
		time.Sleep(pause)
	}

	return none, ""
}

// Hold takes the lock at path where no other run holds it, and says whether it has it. release
// removes the lock file when done, and leaves it otherwise.
func Hold(
	path, command string,
) (release func(done bool), ok bool) { //nolint:nonamedreturns // gocritic
	for range tries {
		file, held, err := attempt(path)
		if err == nil && file != nil {
			sign(file, path, command)

			return func(done bool) {
				if done {
					remove(file, path)
				} else {
					_ = file.Close() //nolint:errcheck // closing drops the lock
				}
			}, true
		}

		if held {
			break
		}

		time.Sleep(pause)
	}

	return func(bool) {}, false
}

type attempts struct {
	reached time.Time
	failed  int
}

func (a *attempts) count(path string, held bool, err error) {
	switch {
	case held || err == nil:
		a.failed, a.reached = 0, time.Now()
	case vanishing(path, err) && time.Since(a.reached) < patience:
		a.failed = 0
	default:
		a.failed++
	}
}

// sign writes who holds the lock, and never through a link that a project brought with it.
func sign(file *os.File, path, command string) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}

	line := fmt.Appendf(nil, "%s %d\n", command, os.Getpid())
	_ = file.Truncate(0)         //nolint:errcheck // a name only
	_, _ = file.WriteAt(line, 0) //nolint:errcheck // a name only
}

func holder(path string) string {
	const unknown = "another rtly"

	file, err := os.Open(path) //nolint:gosec // a fixed name
	if err != nil {
		return unknown
	}

	defer func() { _ = file.Close() }() //nolint:errcheck // only read

	text, err := io.ReadAll(io.LimitReader(file, maxSignature))

	found := signature.FindSubmatch(text)
	if err != nil || found == nil {
		return unknown
	}

	return fmt.Sprintf("%s (process %s)", found[1], found[2])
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
