package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// Only a console has a console mode. os.SameFile says a console is NUL on Windows.
func isNull(file *os.File) bool {
	var mode uint32

	return windows.GetConsoleMode(windows.Handle(file.Fd()), &mode) != nil
}

// ansiConsole turns escape codes on in the classic Windows console, which starts without them.
func ansiConsole(out *os.File) bool {
	handle := windows.Handle(out.Fd())

	var mode uint32

	if windows.GetConsoleMode(handle, &mode) != nil {
		return false
	}

	return windows.SetConsoleMode(handle, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}
