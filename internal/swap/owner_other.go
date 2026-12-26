//go:build !unix

package swap

import "io/fs"

func otherOwner(fs.FileInfo) bool { return false }
