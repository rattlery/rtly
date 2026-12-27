package pack_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/pack"
)

const (
	mitText = "Permission is hereby granted, free of charge, to any person"
	gplText = "GNU General Public License, Version 3"
)

// below makes a repository with these files and gives the folder "one" in it.
const rootLicence = "LICENSE"

func below(t *testing.T, licence string, files map[string]string) string {
	t.Helper()

	root := t.TempDir()
	dir := filepath.Join(root, "one")
	man := manifest.Manifest{
		Name: "github.com/acme/one", Version: "1.0.0", Description: "d", License: licence,
		Toolchain: manifest.Hash([]byte("tc")), CacheKey: "", Keywords: nil, Deps: []manifest.Dep{},
		Files: []manifest.File{{Role: "source", Hash: manifest.Hash([]byte("s")), Size: 1}},
	}

	key, code := manifest.CacheKey(man)
	if code != "" {
		t.Fatal(code)
	}

	man.CacheKey = key

	text, err := manifest.Encode(man)
	if err != nil {
		t.Fatal(err)
	}

	all := map[string]string{
		".git/HEAD":                "x",
		"one/lib.rt":               "x",
		"one/" + pack.ManifestFile: string(text),
	}
	maps.Copy(all, files)

	for name, body := range all {
		full := filepath.Join(root, filepath.FromSlash(name))

		err = os.MkdirAll(filepath.Dir(full), 0o750)
		if err == nil {
			err = os.WriteFile(full, []byte(body), 0o600)
		}

		if err != nil {
			t.Fatal(err)
		}
	}

	return dir
}

func shipped(t *testing.T, dir string) []string {
	t.Helper()

	packed, err := pack.Pack(dir)
	if err != nil {
		t.Fatal(err)
	}

	out := make([]string, 0, len(packed.Files))
	for _, file := range packed.Files {
		out = append(out, file.Path)
	}

	return out
}

func TestAFolderLicenceInAnySpellingKeepsTheRootOneOut(t *testing.T) {
	t.Parallel()

	for _, own := range []string{
		"license", "LICENCE", "License.md", "LICENSE.rst", "UNLICENSE", "LICENSE-CC0", "licenses/MIT.txt",
	} {
		dir := below(t, "MIT", map[string]string{rootLicence: mitText, "one/" + own: "own"})

		got := shipped(t, dir)
		if slices.Contains(got, rootLicence) && own != rootLicence || !slices.Contains(got, own) {
			t.Errorf("%s: %v", own, got)
		}
	}
}

func TestARootLicenceTheManifestDoesNotNameIsNotAdded(t *testing.T) {
	t.Parallel()

	dir := below(t, "MIT", map[string]string{rootLicence: gplText})

	said, got := strings.Join(pack.Notes(dir), "\n"), shipped(t, dir)
	if slices.Contains(got, rootLicence) || !strings.Contains(said, "not added") {
		t.Errorf("%v %q", got, said)
	}

	for licence, files := range map[string]map[string]string{
		"MIT":               {rootLicence: mitText},
		"GPL-3.0-or-later":  {"COPYING": gplText},
		"MIT OR Apache-2.0": {"LICENSE-MIT": mitText, "LICENSE-APACHE": "Apache License, Version 2.0"},
	} {
		got := shipped(t, below(t, licence, files))
		for name := range files {
			if !slices.Contains(got, name) {
				t.Errorf("%s: %v", licence, got)
			}
		}
	}
}

func TestARootLicenceIsLentInAnySpellingOfItsName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"LICENCE", "License.md", "licence.txt", "UNLICENSE", "copying"} {
		got := shipped(t, below(t, "MIT", map[string]string{name: mitText}))
		if !slices.Contains(got, name) {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestASourceFileNamedLikeALicenceKeepsTheRootOne(t *testing.T) {
	t.Parallel()

	for _, own := range []string{"license.rt", "copyright.rs", "licence_check.antt"} {
		got := shipped(
			t,
			below(t, "MIT", map[string]string{rootLicence: mitText, "one/" + own: "x"}),
		)
		if !slices.Contains(got, rootLicence) {
			t.Errorf("%s: %v", own, got)
		}
	}
}
