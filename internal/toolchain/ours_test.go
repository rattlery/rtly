package toolchain_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/toolchain"
)

func TestOursIsOnlyALinkIntoARtlyVersion(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	slot := filepath.Join(root, "toolchains", "cargo-rattle")

	for _, folder := range []string{filepath.Join(slot, "bin"), filepath.Join(root, "bin")} {
		err := os.MkdirAll(folder, 0o700)
		if err != nil {
			t.Fatal(err)
		}
	}

	err := os.Symlink(filepath.Join(slot, "bin", "rattle"), filepath.Join(root, "bin", "rattle"))
	if err != nil {
		t.Skip("no links here:", err)
	}

	if toolchain.Ours(root, "rattle") {
		t.Error("a link into another tool's toolchain counts as rtly's")
	}

	err = os.WriteFile(filepath.Join(slot, ".package"), []byte(`{"sha256":"ab"}`), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	if !toolchain.Ours(root, "rattle") {
		t.Error("a link into a marked toolchain is not rtly's")
	}
}
