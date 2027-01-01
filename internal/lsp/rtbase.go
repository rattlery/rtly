package lsp

import (
	"crypto/md5" //nolint:gosec // Bazel names an output base by this hash
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

var errBazelRuns = errors.New("the Bazel server of the copy still runs")

// removeCopy removes a folder that held a copy. One under a second name is never used again, so
// the output base Bazel made for it goes too, once its server is gone.
func (l *live) removeCopy(dir string) error {
	if !strings.Contains(filepath.Base(dir), "-") {
		return l.removeAll(dir)
	}

	base := ownBase(dir)
	if base != "" {
		if l.serves(base) {
			// The link to the output base is all that stays, for a later start.
			return errors.Join(l.empty(dir), errBazelRuns)
		}

		err := unlock(base)
		if err == nil {
			err = l.removeAll(base)
		}

		if err != nil {
			return err
		}
	}

	return l.removeAll(dir)
}

// ownBase is the output base Bazel made for the workspace in dir, or empty where that is not sure.
func ownBase(dir string) string {
	out, err := os.Readlink(filepath.Join(dir, outLink))
	if err != nil {
		return ""
	}

	// The link leads to <base>/execroot/<workspace>/bazel-out.
	base := filepath.Dir(filepath.Dir(filepath.Dir(out)))

	// Bazel writes the workspace of an output base into this file.
	marker := filepath.Join(base, "DO_NOT_BUILD_HERE")

	owner, err := os.ReadFile(marker) //nolint:gosec // compared only
	if err != nil {
		return ""
	}

	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || string(owner) != dir && string(owner) != resolved {
		return ""
	}

	// Bazel's default name. A folder the user named may hold more than this copy's output.
	sum := md5.Sum(owner) //nolint:gosec // Bazel's naming, no protection rests on it
	if filepath.Base(base) != hex.EncodeToString(sum[:]) {
		return ""
	}

	return base
}

func (l *live) serves(base string) bool {
	pid, err := os.ReadFile(filepath.Join(base, "server", "server.pid.txt")) //nolint:gosec // a pid

	return err == nil && l.alive(strings.TrimSpace(string(pid)))
}

// procRuns asks Linux, the only system the copy is built on.
func procRuns(pid string) bool {
	_, err := os.Stat("/proc/" + filepath.Base(pid))

	return err == nil
}

// empty removes what a copy holds, without the link to its output base.
func (l *live) empty(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err //nolint:wrapcheck // never shown
	}

	var failed []error

	for _, entry := range entries {
		if entry.Name() != outLink {
			failed = append(failed, l.removeAll(filepath.Join(dir, entry.Name())))
		}
	}

	return errors.Join(failed...)
}

// unlock lets the folders Bazel made read-only be emptied.
func unlock(base string) error {
	//nolint:wrapcheck // never shown
	return filepath.WalkDir(base, func(at string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return err
		}

		return os.Chmod(at, ownFolder) //nolint:gosec // inside an output base of our own copy
	})
}
