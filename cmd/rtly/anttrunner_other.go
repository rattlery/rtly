//go:build !linux

package main

import "os/exec"

func raiseLimits() {}

func ownGroup(*exec.Cmd) {}

func killedBySignal(error) bool { return false }
