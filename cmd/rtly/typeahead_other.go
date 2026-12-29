//go:build !windows && !linux

package main

import (
	"os"

	"golang.org/x/sys/unix"
)

// TIOCFLUSH takes FREAD to drop what has not been read.
const flushInput = 1

func flushTyped(file *os.File) {
	fd := int(file.Fd())
	_ = unix.IoctlSetPointerInt(fd, unix.TIOCFLUSH, flushInput) //nolint:errcheck // best effort
}
