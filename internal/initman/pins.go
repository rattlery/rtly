package initman

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const firstFullNames = 13

var rtlyPin = regexp.MustCompile(
	`(?:rtly/releases/download/|ci/gitlab/publish-|rattlery/action@.*\r?\n\s+with:\r?\n\s+version: )` +
		`["']?v?(\d+\.\d+\.\d+)`,
)

// PinnedRtly is the rtly version the CI file at path runs, or "".
func PinnedRtly(path string) string {
	raw, err := os.ReadFile(path) //nolint:gosec // the project folder
	if err != nil {
		return ""
	}

	found := rtlyPin.FindSubmatch(raw)
	if found == nil {
		return ""
	}

	return string(found[1])
}

// OldCI names the CI files that run an rtly too old to read full package names.
func OldCI(dir string) []string {
	root := placeOf(dir).root
	files := []string{".gitlab-ci.yml"}

	for _, pattern := range []string{"*.yml", "*.yaml"} {
		found, err := filepath.Glob(filepath.Join(root, ".github", "workflows", pattern))
		if err != nil {
			continue
		}

		for _, path := range found {
			files = append(files, ".github/workflows/"+filepath.Base(path))
		}
	}

	var out []string

	for _, file := range files {
		pin := PinnedRtly(filepath.Join(root, file))
		if beforeFullNames(pin) {
			out = append(out, file+" pins rtly v"+pin+", which cannot publish this project "+
				"any more: raise it to v0.13.0 or newer")
		}
	}

	return out
}

func beforeFullNames(version string) bool {
	rest, zero := strings.CutPrefix(version, "0.")
	minor, _, _ := strings.Cut(rest, ".")
	number, err := strconv.Atoi(minor)

	return zero && err == nil && number < firstFullNames
}
