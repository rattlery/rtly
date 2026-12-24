package main

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/lock"
)

func TestInitAndPackWaitForTheFolderTheyInstallInto(t *testing.T) {
	oneHub(t)
	t.Chdir(t.TempDir())
	put(t, filepath.Join("sub", "MODULE.bazel"), "module(name = \"sub\")\n")

	err := lock.Write("sub", lock.File{Packages: nil})
	if err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{cmdInit, "sub"},
		{
			cmdPack, "sub", flagName, libName, flagVersion, ver100, flagDescription, "d",
			flagLicense, "BSD-3-Clause", flagToolchain, "v1", "--out", t.TempDir(),
		},
	} {
		path := filepath.Join("sub", projectLockPath)

		waitsForLock(t, path, func(ctx context.Context, errOut *lockBell) {
			run(ctx, args, strings.NewReader(""), io.Discard, errOut)
		})
	}
}
