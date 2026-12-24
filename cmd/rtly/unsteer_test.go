package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

const versionPin = ".bazelversion"

func TestDownloadedRootDoesNotSteerBazel(t *testing.T) {
	t.Parallel()

	for version, stays := range map[string]bool{
		"9.3.1\n": true, "9.3.1\n# why\n": true, "9.3.1\r\n\r\n# why\r\n": true,
		"fork/9.3.1\n": false, "../x": false, "8.x": false, "latest": false,
		"9.3.1 # why\n": false, "9.3.1\n8.0.0\n": false,
	} {
		root := t.TempDir()
		files := map[string]bool{
			versionPin: stays, ".bazeliskrc": false, bazel.IgnoreFile: true,
			"tools/bazel": false, "tools/bazel.bat": false, "tools/bazel.ps1": false,
			"tools/bazel.linux-x86_64": false, "tools/bazel.bzl": true, "tools/BUILD": true,
			"tools/bazel.BUILD": true, "tools/bazel.rc": true,
		}

		for name := range files {
			put(t, filepath.Join(root, name), version)
		}

		if said := unsteer(root); (said == "") != stays {
			t.Errorf("%q: said %q", version, said)
		}

		for name, want := range files {
			_, err := os.Stat(filepath.Join(root, name))
			if (err == nil) != want {
				t.Errorf("%q: %s stays = %t", version, name, err == nil)
			}
		}
	}
}
