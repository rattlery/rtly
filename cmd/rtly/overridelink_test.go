package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOverrideNamesALinkOnceAndWritesNothingThroughIt(t *testing.T) {
	const rcName = ".bazelrc"

	for _, link := range []string{".rtly", filepath.Join(".rtly", "override"), rcName} {
		t.Run(link, func(t *testing.T) {
			outside := t.TempDir()
			put(t, filepath.Join(outside, "rc"), "")
			t.Chdir(t.TempDir())
			put(t, moduleFile, "module(name = \"app\")\n")
			put(t, "src/"+moduleFile, "module(name = \"x\")\n")

			target := outside
			if link == rcName {
				target = filepath.Join(outside, "rc")
			}

			err := os.MkdirAll(filepath.Dir(link), 0o700)
			if err != nil {
				t.Fatal(err)
			}

			err = os.Symlink(target, link)
			if err != nil {
				t.Skip(err)
			}

			code, out, errText := runCLI(t, cmdOverride, "github.com/acme/x", "src")
			all := out + errText

			found, err := os.ReadDir(outside)
			if code == exitOK || strings.Count(all, "is a link that leaves the project") != 1 ||
				err != nil || len(found) != 1 {
				t.Fatal(code, all, found, err)
			}
		})
	}
}
