package bazel

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// VendorDir holds copies of dependencies, whose BUILD files are not the project's.
const VendorDir = "vendor"

// BuildNames are the names of a BUILD file, the one Bazel prefers first.
func BuildNames() []string { return []string{"BUILD.bazel", "BUILD"} }

// Skipped tells whether a folder of this name is never part of the project.
func Skipped(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "bazel-") ||
		name == "node_modules"
}

// BuildFiles lists the BUILD files of the project. Other workspaces and dependencies are left out.
func BuildFiles(dir string) []string {
	var out []string

	visit := func(rel string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return nil //nolint:nilerr // an unreadable folder holds no target
		}

		folder := filepath.Join(dir, rel)

		if rel != "." {
			_, nested := os.Stat(filepath.Join(folder, moduleFile))
			if nested == nil || entry.Name() == VendorDir || Skipped(entry.Name()) {
				return fs.SkipDir
			}
		}

		for _, name := range BuildNames() {
			info, statErr := os.Stat(filepath.Join(folder, name))
			if statErr == nil && !info.IsDir() {
				out = append(out, path.Join(rel, name))

				break
			}
		}

		return nil
	}

	_ = fs.WalkDir(os.DirFS(dir), ".", visit) //nolint:errcheck // visit never fails

	return out
}
