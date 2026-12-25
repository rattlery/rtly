//go:build unix

package swap

import (
	"io/fs"
	"os"
	"syscall"
)

func otherOwner(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)

	return ok && int(stat.Uid) != os.Geteuid()
}
