package bazel

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/starlark"
)

const workspaceFile = "WORKSPACE"

var (
	importLine = regexp.MustCompile(`(?m)^[ \t]*(try-)?import[ \t]+("[^"\n]*"|'[^'\n]*'|\S+)`)
	localCall  = regexp.MustCompile(
		`(?s)\b(?:local_path_override|(?:new_)?local_repository)\s*\(` +
			starlark.CallArgs + `\)`,
	)
)

func isModule(name string) bool {
	return strings.HasSuffix(name, moduleFile) ||
		slices.Contains(
			[]string{workspaceFile, workspaceFile + ".bazel", workspaceFile + ".bzlmod"},
			name,
		)
}

// home is the folder of the module or workspace that holds folder.
func (s *search) home(folder string) string {
	for current := folder; ; current = filepath.Dir(current) {
		for _, name := range []string{moduleFile, workspaceFile, workspaceFile + ".bazel"} {
			_, err := os.Stat(filepath.Join(current, name)) //nolint:gosec // only looks for it
			if err == nil {
				return current
			}
		}

		if current == filepath.Dir(current) {
			return s.dir
		}
	}
}

func from(home, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}

	return filepath.Join(home, path)
}

// imports reads the files that the import lines of an rc file name, wherever they are.
func (s *search) imports(text, home string) {
	for _, line := range importLine.FindAllStringSubmatch(text, -1) {
		path := strings.ReplaceAll(strings.Trim(line[2], `"'`), "%workspace%", home)
		s.imported(from(home, path), home, line[1] != "")
	}
}

func (s *search) imported(full, home string, optional bool) {
	if s.seen[full] {
		return
	}

	s.seen[full] = true
	info, err := os.Stat(full)

	switch {
	// Bazel skips a try-import that is not there, such as a user's own file in the project.
	case errors.Is(err, fs.ErrNotExist) && optional && s.inside(full):
	case err != nil || !info.Mode().IsRegular():
		s.unread(full)
	default:
		s.read(full, home, true)
	}
}

// localFolders reads the folders outside the project that a module file takes a module from.
func (s *search) localFolders(file *source, home string) {
	for _, call := range localCall.FindAllStringSubmatch(file.text, -1) {
		path, found := starlark.Path(call[1])

		switch {
		case !found:
		case path == "":
			s.keepAll(file.path, whyAway)
		default:
			s.outside(from(home, path))
		}
	}
}

func (s *search) outside(full string) {
	if s.inside(full) || s.seen[full] {
		return
	}

	s.seen[full] = true
	s.folder(full, []os.FileInfo{s.top})
}
