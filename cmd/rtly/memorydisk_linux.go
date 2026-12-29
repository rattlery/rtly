package main

import "golang.org/x/sys/unix"

func memoryDisk(dir string) bool {
	var stat unix.Statfs_t

	return unix.Statfs(dir, &stat) == nil && stat.Type == unix.TMPFS_MAGIC
}
