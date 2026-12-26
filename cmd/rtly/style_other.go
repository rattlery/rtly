//go:build !windows

package main

import "os"

func ansiConsole(*os.File) bool { return true }

func isNull(file *os.File) bool {
	info, err := file.Stat()
	null, nullErr := os.Stat(os.DevNull)

	return err == nil && nullErr == nil && os.SameFile(info, null)
}
