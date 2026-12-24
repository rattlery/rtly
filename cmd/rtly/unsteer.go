package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Bazelisk runs no tools/bazel wrapper with this set.
const noWrapper = "BAZELISK_SKIP_WRAPPER=1"

var plainVersion = regexp.MustCompile(`^\d+\.\d+\.\d+[0-9A-Za-z.-]*$`)

const pinLeftOut = "Left out the package's .bazelversion: it is not a plain version such as 9.3.1."

// unsteer leaves out of a downloaded package what makes Bazel's launcher run or download another
// program, and returns what to say about it. A .bazelversion that only names a version stays.
func unsteer(root string) string {
	said := ""

	entries, _ := os.ReadDir(root) //nolint:errcheck // Bazel reports a folder it cannot read
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())

		switch strings.ToLower(entry.Name()) {
		case ".bazeliskrc":
			removeAll(path)
		case ".bazelversion":
			version, err := os.ReadFile(path) //nolint:gosec // the unpacked package
			if err != nil || !plainPin(string(version)) {
				removeAll(path)

				said = pinLeftOut
			}
		case "tools":
			dropWrappers(path)
		default:
		}
	}

	return said
}

// plainPin is a version on the first line, which is all Bazelisk reads, then only comments.
func plainPin(text string) bool {
	first, rest, _ := strings.Cut(text, "\n")
	for line := range strings.SplitSeq(rest, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			return false
		}
	}

	return plainVersion.MatchString(strings.TrimSpace(first))
}

// The distribution's launcher ignores skipWrapper, so the file itself has to go.
func dropWrappers(tools string) {
	entries, _ := os.ReadDir(tools) //nolint:errcheck // tools may be a file
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		wrapper := name == "bazel" || strings.HasPrefix(name, "bazel.") &&
			!slices.Contains([]string{".bzl", ".build", ".rc"}, filepath.Ext(name))

		if wrapper && !entry.IsDir() {
			removeAll(filepath.Join(tools, entry.Name()))
		}
	}
}
