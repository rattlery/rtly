package bazel_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

func TestListedNeverLooksAtTheFolder(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	err := os.MkdirAll(filepath.Join(dir, ".rtly"), 0o750)
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, ".rtly", "override.bazelrc"), []byte(
			"# github.com/acme/lib ../nowhere\n"+
				"common --override_module=acme__lib=x\n"), 0o600)
	}

	if err != nil {
		t.Fatal(err)
	}

	got := bazel.Listed(dir)
	if len(got) != 1 || got[0].Missing {
		t.Fatalf("%+v", got)
	}
}
