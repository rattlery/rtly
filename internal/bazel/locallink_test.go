package bazel_test

import (
	"os"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

func TestARefusedLinkAsksForDeveloperMode(t *testing.T) {
	t.Parallel()

	refused := bazel.RefusedLink(
		"BUILD",
		&os.LinkError{Op: "symlink", Old: "a", New: "b", Err: bazel.ErrNoLinkRight},
	)
	if !strings.Contains(refused.Error(), "Developer Mode") {
		t.Fatal(refused)
	}

	other := bazel.RefusedLink("BUILD", os.ErrExist)
	if strings.Contains(other.Error(), "Developer Mode") {
		t.Fatal(other)
	}
}
