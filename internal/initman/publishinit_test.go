package initman_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/pack"
)

func TestInitNamesTheNewestTagAndTakesTheRootLicence(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	put(t, root, "LICENSE", "Permission to use, copy, modify, and/or distribute this software.\n")

	sub := filepath.Join(root, "one")

	err := os.Mkdir(sub, 0o750)
	if err != nil {
		t.Fatal(err)
	}

	put(t, sub, "README.md", "# one\n\nA library.\n")

	for _, args := range [][]string{
		{gitInit, "-q"},
		{
			"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false",
			"commit", "-q", "--allow-empty", "-m", "x",
		},
		{"tag", "--no-sign", "one-v0.1.0-preview.1"},
		{"tag", "--no-sign", "v9.9.9"},
	} {
		_, err = pack.Git(t.Context(), root, args...)
		if err != nil {
			t.Fatal(err)
		}
	}

	var opts initman.Options

	opts.Name = "github.com/acme/one"

	_ = initman.Infer(t.Context(), sub, &opts) //nolint:errcheck // no toolchain here

	if opts.License != "ISC" || !slices.ContainsFunc(opts.Notes, func(note string) bool {
		return strings.Contains(note, "the newest tag is one-v0.1.0-preview.1: pass --version")
	}) {
		t.Error(opts.License, opts.Notes)
	}
}
