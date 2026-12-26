package claims_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func TestNoNoteForALinkOnlyLinuxCanFill(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "linux" && runtime.GOARCH == "amd64" {
		t.Skip("x86-64 Linux has a toolchain to link")
	}

	dir := t.TempDir()
	line := "local_path_override(module_name = \"rattle\", path = \"" + claims.Link + "\")\n"

	err := os.WriteFile(filepath.Join(dir, "MODULE.bazel"), []byte(line), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	if note := claims.Mismatch(dir, t.TempDir(), ""); note != "" {
		t.Error(note)
	}
}
