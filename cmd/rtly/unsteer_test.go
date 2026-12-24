package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDownloadedRootDoesNotSteerBazel(t *testing.T) {
	t.Parallel()

	for version, stays := range map[string]bool{"9.3.1\n": true, "fork/9.3.1\n": false, "../x": false} {
		root := t.TempDir()
		files := map[string]bool{
			".bazelversion": stays, ".bazeliskrc": false, ".bazelignore": true,
			"tools/bazel": false, "tools/bazel.bat": false, "tools/bazel.ps1": false,
			"tools/bazel.linux-x86_64": false, "tools/bazel.bzl": true, "tools/BUILD": true,
		}

		for name := range files {
			put(t, filepath.Join(root, name), version)
		}

		unsteer(root)

		for name, want := range files {
			_, err := os.Stat(filepath.Join(root, name))
			if (err == nil) != want {
				t.Errorf("%q: %s stays = %t", version, name, err == nil)
			}
		}
	}
}
