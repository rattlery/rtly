package claims

import (
	"path/filepath"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/pack"
)

//nolint:gochecknoglobals // fixed list of folders that hold samples, not the package
var sampleDirs = []string{
	"example", "examples", "test", "tests", "testdata", "research", "notes", "bench",
}

// HasLibrary tells whether Bazel proves this project: the hub can claim a library of it, or its
// root BUILD file names one, so that what is wrong with it gets said.
func HasLibrary(dir string) bool {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return core.IsBazel(dir)
	}

	return libraryIn(pack.NewListing(abs))
}

func libraryIn(listing *pack.Listing) bool {
	if core.IsBazel(listing.Dir) {
		return true
	}

	if !namesLibrary(listing) {
		return false
	}

	_, err := shipped(listing)

	return err == nil
}

func skipped(name string) bool {
	return bazel.Skipped(name)
}

func sample(rel string) bool {
	return slices.ContainsFunc(strings.Split(rel, "/"), func(part string) bool {
		return slices.Contains(sampleDirs, part)
	})
}
