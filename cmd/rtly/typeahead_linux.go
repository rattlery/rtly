package main

import (
	"os"

	"golang.org/x/sys/unix"
)

func flushTyped(file *os.File) {
	fd := int(file.Fd())
	_ = unix.IoctlSetInt(fd, unix.TCFLSH, unix.TCIFLUSH) //nolint:errcheck // best effort
}
