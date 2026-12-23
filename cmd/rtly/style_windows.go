package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// ansiConsole turns escape codes on in the classic Windows console, which starts without them.
func ansiConsole(out *os.File) bool {
	handle := windows.Handle(out.Fd())

	var mode uint32

	if windows.GetConsoleMode(handle, &mode) != nil {
		return false
	}

	return windows.SetConsoleMode(handle, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}
