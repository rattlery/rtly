package lsp

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// An editor has no console, so Windows would open one for the child and flash it up.
func noWindow(cmd *exec.Cmd) {
	attr := new(syscall.SysProcAttr)
	attr.CreationFlags = windows.CREATE_NO_WINDOW
	cmd.SysProcAttr = attr
}

func ownGroup(*exec.Cmd) {}
