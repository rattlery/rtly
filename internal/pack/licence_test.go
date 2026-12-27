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
		"LICENSE-MIT", "LICENSE-APACHE-2.0", "LICENSE.MIT", "COPYING.LESSER", "UNLICENSE.txt",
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

const gpl3Text = `                    GNU GENERAL PUBLIC LICENSE
                       Version 3, 29 June 2007

  13. Use with the GNU Affero General Public License.

  Notwithstanding any other provision of this License, you have permission to link or
combine any covered work with a work licensed under version 3 of the GNU Affero General
Public License into a single combined work.`

const agplText = `                    GNU AFFERO GENERAL PUBLIC LICENSE
                       Version 3, 19 November 2007

  13. Remote Network Interaction; Use with the GNU General Public License.`

func TestAGPLThatMentionsTheAfferoOneIsNotIt(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]string{
		gpl3Text: "GPL-3.0-only",
		agplText: "AGPL-3.0-only",
		"under the GNU Affero General Public License, version 3": "AGPL-3.0-only",
	} {
		if got := pack.LicenceID([]byte(text)); got != want {
			t.Errorf("%.60q: %s, want %s", text, got, want)
		}
	}
}

func TestALicenceGitIgnoresLetsTheRootOneIn(t *testing.T) {
	t.Parallel()

	dir := below(t, "MIT", map[string]string{rootLicence: mitText})
	root := filepath.Dir(dir)

	err := os.RemoveAll(filepath.Join(root, ".git"))
	if err == nil {
		_, err = pack.Git(t.Context(), root, "init", "-q")
	}

	if err == nil {
		err = os.WriteFile(filepath.Join(root, ".gitignore"), []byte("COPYING\n"), 0o600)
	}

	if err == nil {
		err = os.WriteFile(filepath.Join(dir, "COPYING"), []byte("local"), 0o600)
	}

	if err != nil {
		t.Fatal(err)
	}

	got := shipped(t, dir)
	if !slices.Contains(got, rootLicence) || slices.Contains(got, "COPYING") {
		t.Error(got)
	}
}

func TestARootLicenceThatIsALinkIsLent(t *testing.T) {
	t.Parallel()

	dir := below(t, "MIT", map[string]string{"texts/mit": mitText})

	err := os.Symlink(filepath.Join("texts", "mit"), filepath.Join(filepath.Dir(dir), rootLicence))
	if err != nil {
		t.Skip("no symlinks here:", err)
	}

	got := shipped(t, dir)
	if !slices.Contains(got, rootLicence) {
		t.Error(got)
	}
}

func TestMPLThatNamesTheGPLFamilyIsStillMPL(t *testing.T) {
	t.Parallel()

	text := `Mozilla Public License, version 2.0

1.12. "Secondary License"
      means either the GNU General Public License, Version 2.0, the GNU Lesser
      General Public License, Version 2.1, the GNU Affero General Public
      License, Version 3.0, or any later versions of those licenses.`

	if got := pack.LicenceID([]byte(text)); got != "MPL-2.0" {
		t.Error(got)
	}
}

func TestARootLicenceLinkThatLeavesTheRepositoryIsSaid(t *testing.T) {
	t.Parallel()

	dir := below(t, "MIT", nil)
	outside := filepath.Join(t.TempDir(), "mit")

	err := os.WriteFile(outside, []byte(mitText), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	err = os.Symlink(outside, filepath.Join(filepath.Dir(dir), rootLicence))
	if err != nil {
		t.Skip("no symlinks here:", err)
	}

	said := strings.Join(pack.Notes(dir), "\n")
	if !strings.Contains(said, rootLicence+" is not added to the package, since it is a link") ||
		slices.Contains(shipped(t, dir), rootLicence) {
		t.Error(said)
	}
}

func TestASourceFileNamedLikeALicenceKeepsTheRootOne(t *testing.T) {
	t.Parallel()

	for _, own := range []string{
		"license.rt", "copyright.rs", "licence_check.antt", "license.c", "copyright.py",
		"license-mit.go", "COPYING.h", "licenses.json",
	} {
		got := shipped(
			t,
			below(t, "MIT", map[string]string{rootLicence: mitText, "one/" + own: "x"}),
		)
		if !slices.Contains(got, rootLicence) {
			t.Errorf("%s: %v", own, got)
		}
	}
}
