package claims

import (
	"path/filepath"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
)

//nolint:gochecknoglobals // fixed list of folders that hold samples, not the package
var sampleDirs = []string{
	"example", "examples", "test", "tests", "testdata", "research", "notes", "bench",
}

// HasLibrary tells whether Bazel proves this project: the hub can claim a library of it, or its
// root BUILD file names one, so that what is wrong with it gets said.
func HasLibrary(dir string) bool {
	if core.IsBazel(dir) {
		return true
	}

	abs, err := filepath.Abs(dir)
	if err != nil || !namesLibrary(abs) {
		return false
	}

	_, err = shipped(abs)

	return err == nil
}

func skipped(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "bazel-") ||
		name == "node_modules"
}

func sample(rel string) bool {
	return slices.ContainsFunc(strings.Split(rel, "/"), func(part string) bool {
		return slices.Contains(sampleDirs, part)
	})
}
