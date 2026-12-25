//go:build !unix

package bazel

import "io/fs"

// Mode bits and owners say nothing about access here.
func ownerOf(fs.FileInfo) (int, bool) { return 0, false }
