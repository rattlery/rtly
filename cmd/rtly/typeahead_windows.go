package main

import (
	"os"

	"golang.org/x/sys/windows"
)

func flushTyped(file *os.File) {
	_ = windows.FlushConsoleInputBuffer(windows.Handle(file.Fd())) //nolint:errcheck // best effort
}
