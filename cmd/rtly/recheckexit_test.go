package main

import (
	"testing"

	"github.com/rattlery/rtly/internal/toolchain"
)

func TestRecheckWithoutAWorkspaceIsUnsupported(t *testing.T) {
	t.Parallel()

	got := finish(cmdRecheck, toolchain.ErrNoWorkspace, exitRefused)
	if got != exitUnsupported {
		t.Fatalf("exit %d", got)
	}
}
