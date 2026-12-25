package initman

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/rattlery/core/canon"
	"github.com/rattlery/rtly/internal/swap"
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

	var out []string

	for _, file := range ciFiles(root) {
		pin := PinnedRtly(filepath.Join(root, file))
		if beforeFullNames(pin) {
			out = append(out, file+" pins rtly v"+pin+", which cannot publish this project "+
				"any more: raise it to v0.13.0 or newer")
		}
	}

	return out
}

// OldTagCheck names the CI files whose tag check cannot read this rattlery.json.
func OldTagCheck(dir string) []string {
	if oneLine(filepath.Join(dir, "rattlery.json")) {
		return nil
	}

	root := placeOf(dir).root

	var out []string

	for _, file := range ciFiles(root) {
		path := filepath.Join(root, file)

		raw, err := os.ReadFile(path) //nolint:gosec // the project folder
		if err != nil {
			continue
		}

		included := bytes.Contains(raw, []byte(gitlabBase)) &&
			!newer(PinnedRtly(path), lastOldCheck)
		if included || bytes.Contains(raw, []byte(oldSed)) {
			out = append(out, file+" cannot read the version from this rattlery.json, "+
				"so it fails after you push the tag: run rtly init --ci first")
		}
	}

	return out
}

// oneLine also says true for a file that is missing, which other lines report.
func oneLine(path string) bool {
	raw, err := os.ReadFile(path) //nolint:gosec // the project folder
	if err != nil {
		return true
	}

	text, err := swap.Text(raw)
	if err != nil {
		return true
	}

	_, err = canon.Parse(bytes.TrimRight(text, "\r\n"), canon.MaxInput)

	return err == nil
}

func ciFiles(root string) []string {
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

	return files
}

func beforeFullNames(version string) bool {
	rest, zero := strings.CutPrefix(version, "0.")
	minor, _, _ := strings.Cut(rest, ".")
	number, err := strconv.Atoi(minor)

	return zero && err == nil && number < firstFullNames
}
