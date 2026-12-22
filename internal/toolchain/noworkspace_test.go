package toolchain_test

import (
	"errors"
	"testing"

	"github.com/rattlery/rtly/internal/toolchain"
)

func TestWorkspaceMissing(t *testing.T) {
	t.Parallel()

	_, err := toolchain.Workspace(t.TempDir())
	if !errors.Is(err, toolchain.ErrNoWorkspace) {
		t.Fatalf("got %v", err)
	}
}
