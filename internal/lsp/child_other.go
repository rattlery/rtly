//go:build !windows

package lsp

import (
	"os/exec"
	"syscall"
)

func noWindow(*exec.Cmd) {}

// ownGroup makes a stop end what cmd started too.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} //nolint:exhaustruct_v5 // only the group
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
