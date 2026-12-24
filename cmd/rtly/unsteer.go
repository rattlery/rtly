package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Bazelisk runs no tools/bazel wrapper with this set.
const skipWrapper = "BAZELISK_SKIP_WRAPPER=1"

var plainVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+[0-9A-Za-z.-]*$`)

// unsteer leaves out of a downloaded package what makes Bazel's launcher run or download another
// program. A .bazelversion that only names a version stays.
func unsteer(root string) {
	entries, _ := os.ReadDir(root) //nolint:errcheck // Bazel reports a folder it cannot read
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())

		switch strings.ToLower(entry.Name()) {
		case ".bazeliskrc":
			removeAll(path)
		case ".bazelversion":
			version, err := os.ReadFile(path) //nolint:gosec // the unpacked package
			if err != nil || !plainVersion.MatchString(strings.TrimSpace(string(version))) {
				removeAll(path)
			}
		case "tools":
			dropWrappers(path)
		}
	}
}

// The distribution's launcher ignores skipWrapper, so the file itself has to go.
func dropWrappers(tools string) {
	entries, _ := os.ReadDir(tools) //nolint:errcheck // tools may be a file
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		wrapper := name == "bazel" ||
			strings.HasPrefix(name, "bazel.") && filepath.Ext(name) != ".bzl"

		if wrapper && !entry.IsDir() {
			removeAll(filepath.Join(tools, entry.Name()))
		}
	}
}
