//go:build !windows

package lsp

import "os/exec"

func noWindow(*exec.Cmd) {}
