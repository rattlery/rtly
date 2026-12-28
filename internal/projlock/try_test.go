package projlock_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/projlock"
)

func TestTryNamesTheRunThatHoldsTheLock(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "std", ".lock")

	release, busy := projlock.Try(path, "rtly toolchain")
	if busy != "" {
		t.Fatal(busy)
	}

	_, busy = projlock.Try(path, "rtly cache")
	if !strings.HasPrefix(busy, "rtly toolchain (process ") {
		t.Errorf("held by %q", busy)
	}

	release()

	release, busy = projlock.Try(path, "rtly cache")
	if busy != "" {
		t.Fatal(busy)
	}

	release()
}
