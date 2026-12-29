package lsp_test

import (
	"os"
	"slices"
	"unsafe"

	"golang.org/x/sys/windows"
)

// opensWindows reports whether this process has a console window, or the console of the process
// that started it, which is what a child gets without CREATE_NO_WINDOW.
func opensWindows() bool {
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	window, _, _ := kernel.NewProc("GetConsoleWindow").Call() //nolint:errcheck // returns no error

	var attached [64]uint32

	count, _, _ := kernel.NewProc("GetConsoleProcessList").Call( //nolint:errcheck // zero says it
		uintptr(unsafe.Pointer(&attached[0])), //nolint:gosec // as the call asks
		uintptr(len(attached)),
	)
	shared := slices.Contains(
		attached[:min(int(count), len(attached))],
		uint32(os.Getppid()), //nolint:gosec // a process id
	)

	return window != 0 || shared
}
