//go:build linux

package main

import (
	"errors"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	minCPUSeconds = 1800
	minOpenFiles  = 1024
	minProcesses  = 256
	minFileBytes  = 1 << 30
)

func raiseLimits() {
	raise(unix.RLIMIT_CPU, minCPUSeconds)
	raise(unix.RLIMIT_NOFILE, minOpenFiles)
	raise(unix.RLIMIT_NPROC, minProcesses)
	raise(unix.RLIMIT_FSIZE, minFileBytes)

	none := unix.Rlimit{Cur: 0, Max: 0}

	_ = unix.Setrlimit(unix.RLIMIT_CORE, &none) //nolint:errcheck // best effort
}

func raise(resource int, minimum uint64) {
	var limit unix.Rlimit

	err := unix.Getrlimit(resource, &limit)
	if err != nil || limit.Cur >= minimum {
		return
	}

	limit.Cur = min(minimum, limit.Max)

	_ = unix.Setrlimit(resource, &limit) //nolint:errcheck // best effort
}

func ownGroup(cmd *exec.Cmd) {
	attr := new(syscall.SysProcAttr)
	attr.Setpgid = true
	cmd.SysProcAttr = attr
	cmd.Cancel = func() error {
		return unix.Kill(-cmd.Process.Pid, unix.SIGKILL)
	}
}

func killedBySignal(err error) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return false
	}

	status, ok := exit.Sys().(syscall.WaitStatus)

	return ok && status.Signaled()
}
