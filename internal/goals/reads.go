package goals

import (
	"path/filepath"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
)

// OwnRC matches the Bazel settings rtly writes, in a folder that a walk for sources passes over.
const OwnRC = ".rtly/*.bazelrc"

// Reads tells whether a change to a file of this name can change what a check says.
func Reads(name string) bool {
	switch filepath.Base(name) {
	case config.FileName, lock.FileName, pack.ManifestFile, "antt-project.json",
		FoundationMarker,
		"MODULE.bazel", "BUILD", "BUILD.bazel", ".bazelversion":
		return true
	}

	switch filepath.Ext(name) {
	case ".rt", ".antt", ".bzl", ".bazelrc":
		return true
	default:
		return false
	}
}
