//go:build !windows

package main

import "golang.org/x/sys/unix"

func freeBytes(dir string) (uint64, bool) {
	var stat unix.Statfs_t

	err := unix.Statfs(dir, &stat)
	if err != nil {
		return 0, false
	}

	return stat.Bavail * uint64(stat.Bsize), true //nolint:gosec // a block size is never negative
}
