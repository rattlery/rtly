package claims_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func TestAStoppedBuildLeavesNothingNew(t *testing.T) {
	t.Parallel()

	dir := workspace(t, buildFile)
	root := filepath.Dir(dir)
	lock := filepath.Join(root, "MODULE.bazel.lock")
	link := filepath.Join(root, "bazel-bin")
	output := filepath.Join(t.TempDir(), "execroot", "_main")
	mine := filepath.Join(root, "bazel-mine")
	elsewhere := filepath.Join(root, "bazel-out")

	err := os.MkdirAll(output, 0o700)
	if err != nil {
		t.Fatal(err)
	}

	run := func(context.Context, string, ...string) error {
		// Windows may refuse the link, and then only the lock file is checked.
		_ = os.Symlink(output, link)   //nolint:errcheck // see above
		_ = os.Symlink(output, mine)   //nolint:errcheck // see above
		_ = os.Symlink(dir, elsewhere) //nolint:errcheck // see above

		return errors.Join(errBoom, os.WriteFile(lock, []byte("{}"), 0o600))
	}

	_, err = claims.GatherBazel(t.Context(), dir, run)
	if err == nil {
		t.Fatal("no error")
	}

	for _, name := range []string{lock, link} {
		_, err = os.Lstat(name)
		if !os.IsNotExist(err) {
			t.Error("left behind:", name)
		}
	}

	for _, name := range []string{mine, elsewhere} {
		_, err = os.Lstat(name)
		if err != nil && runtime.GOOS != "windows" {
			t.Error("removed:", name)
		}
	}
}
