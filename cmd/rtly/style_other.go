//go:build !windows

package main

import "os"

func ansiConsole(*os.File) bool { return true }
