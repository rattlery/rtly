package bazel

import (
	"os"
	"path/filepath"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/lock"
)

// ProjectDir is the nearest folder at or above here with a project file, or else here.
func ProjectDir(here string) string {
	for dir := here; ; dir = filepath.Dir(dir) {
		for _, name := range []string{config.FileName, lock.FileName} {
			// Not followed, since the editor asks this and a link may name another host.
			//nolint:gosec // only asks whether the file is there
			_, err := os.Lstat(filepath.Join(dir, name))
			if err == nil {
				return dir
			}
		}

		if IsProject(dir) || dir == filepath.Dir(dir) {
			return here
		}
	}
}

// RunDir is where a check of the project in dir runs: the Bazel project it is part of.
func RunDir(dir string) string {
	for up := dir; ; up = filepath.Dir(up) {
		if IsProject(up) {
			return up
		}

		if up == filepath.Dir(up) {
			return dir
		}
	}
}
