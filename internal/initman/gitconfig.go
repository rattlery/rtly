package initman

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var originURL = regexp.MustCompile(
	`(?m)^\[remote "origin"\]\s*\n(?:[ \t]+[^\n]*\n)*?[ \t]+url\s*=\s*(\S+)`,
)

// configOrigin reads the origin address for a machine without git.
func configOrigin(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}

	for {
		config := filepath.Join(gitDir(abs), "config")

		raw, readErr := os.ReadFile(config) //nolint:gosec // the project
		if readErr == nil {
			match := originURL.FindSubmatch(raw)
			if match == nil {
				return ""
			}

			return string(match[1])
		}

		if filepath.Dir(abs) == abs {
			return ""
		}

		abs = filepath.Dir(abs)
	}
}

// gitDir follows the file a worktree has instead of a .git folder.
func gitDir(dir string) string {
	path := filepath.Join(dir, ".git")

	link, found := pointer(dir, path)
	if !found {
		return path
	}

	common, found := pointer(link, filepath.Join(link, "commondir"))
	if !found {
		return link
	}

	return common
}

func pointer(base, file string) (string, bool) {
	raw, err := os.ReadFile(file) //nolint:gosec // git's own files
	if err != nil {
		return "", false
	}

	target := strings.TrimSpace(strings.TrimPrefix(string(raw), "gitdir:"))
	if !filepath.IsAbs(target) {
		target = filepath.Join(base, target)
	}

	return target, true
}
