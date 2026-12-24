package claims

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/rattlery/rtly/internal/bazel"
)

// traces gives what undoes the lock file and Bazel's links that a build adds to root.
func traces(root string) func() {
	before := bazelMade(root)

	return func() {
		for _, name := range bazelMade(root) {
			if !slices.Contains(before, name) {
				_ = os.Remove(filepath.Join(root, name)) //nolint:errcheck // a leftover is harmless
			}
		}
	}
}

func bazelMade(root string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}

	full, err := filepath.Abs(root)
	if err != nil {
		return nil
	}

	links := []string{"bazel-bin", "bazel-out", "bazel-testlogs", "bazel-" + filepath.Base(full)}

	var made []string

	for _, entry := range entries {
		ours := slices.Contains(links, entry.Name()) &&
			bazel.OutputLink(filepath.Join(root, entry.Name()))
		if entry.Name() == moduleFile+".lock" || ours {
			made = append(made, entry.Name())
		}
	}

	return made
}
