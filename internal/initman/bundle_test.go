package initman_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/pack"
)

const (
	srcFile     = "src/a.rt"
	buildName   = "BUILD.bazel"
	licenceName = "LICENSE"
)

const bundleBuild = `rattle_library(
    name = "semver",
)
`

const rootModule = "MODULE.bazel"

func source(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()

	for name, body := range map[string]string{
		buildName: bundleBuild, rootModule: "module(name = \"semver\")\n", "WORKSPACE": "w",
		".bazelrc": "x", licenceName: "l", srcFile: "a",
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(path), 0o750)
		if err != nil {
			t.Fatal(err)
		}

		err = os.WriteFile(path, []byte(body), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	return dir
}

func entries(t *testing.T, out string) []string {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join(out, initman.ArchiveFile)) //nolint:gosec // test temp dir
	if err != nil {
		t.Fatal(err)
	}

	zipReader, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}

	var got []string

	for reader := tar.NewReader(zipReader); ; {
		hdr, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return got
		}

		if err != nil {
			t.Fatal(err)
		}

		got = append(got, hdr.Name)
	}
}

func TestBundleDropsBazelRootFiles(t *testing.T) {
	t.Parallel()

	dir, out := source(t), t.TempDir()

	err := initman.Bundle(t.Context(), dir, out, "", options())
	if err != nil {
		t.Fatal(err)
	}

	want := []string{buildName, licenceName, rootModule, "rattlery.json", srcFile}
	if got := entries(t, out); !slices.Equal(got, want) {
		t.Errorf("entries = %v, want %v", got, want)
	}

	full := filepath.Join(out, initman.ClaimsFile)

	claimed, err := os.ReadFile(full) //nolint:gosec // test temp dir
	if err != nil || !strings.Contains(string(claimed), "memory safe") ||
		strings.Contains(string(claimed), `"status":"proved"`) {
		t.Errorf("claims = %s, %v", claimed, err)
	}

	_, err = os.Stat(filepath.Join(dir, rootModule))
	if err != nil {
		t.Errorf("the source folder changed: %v", err)
	}
}

func TestBundleLeavesOutAnIgnoredModule(t *testing.T) {
	t.Parallel()

	dir, out := source(t), t.TempDir()
	installed := filepath.Join(dir, ".rtly", "pkgs", "github.com", "rattlery", "hex", "1.0.0")

	err := os.MkdirAll(installed, 0o750)
	if err != nil {
		t.Fatal(err)
	}

	put(t, installed, "rattlery.json", "{}")

	files := map[string]string{
		".gitignore": "MODULE.bazel\n",
		rootModule:   "bazel_dep(name = \"hex\", repo_name = \"hx\")\n",
		buildName:    "rattle_library(\n    name = \"semver\",\n    deps = [\"@hx//:hex\"],\n)\n",
		"rtly.lock": "[[package]]\nname = \"github.com/rattlery/hex\"\nversion = \"1.0.0\"\n" +
			"sha256 = \"ab\"\nindex = 1\ndirect = true\n",
	}

	for name, body := range files {
		put(t, dir, name, body)
	}

	_, err = pack.Git(t.Context(), dir, "init", "-q")
	if err != nil {
		t.Fatal(err)
	}

	opts := options()

	err = initman.Bundle(t.Context(), dir, out, "", opts)
	if err != nil {
		t.Fatal(err)
	}

	if got := entries(t, out); slices.Contains(got, rootModule) {
		t.Errorf("entries = %v", got)
	}

	if notes := strings.Join(opts.Notes, "\n"); !strings.Contains(notes, "need it for @hx") {
		t.Errorf("notes = %q", notes)
	}
}

func TestBundlePrebuiltSkipsTheSourceCheck(t *testing.T) {
	t.Parallel()

	opts := options()
	opts.Prebuilt = true
	out := t.TempDir()

	err := initman.Bundle(t.Context(), source(t), out, "", opts)
	if err != nil {
		t.Fatal(err)
	}

	full := filepath.Join(out, initman.ClaimsFile)

	claimed, err := os.ReadFile(full) //nolint:gosec // test temp dir
	if err != nil || strings.Contains(string(claimed), "memory safe") ||
		!strings.Contains(string(claimed), "\"properties\":[]") {
		t.Errorf("claims = %s, %v", claimed, err)
	}
}

func TestBundleReadsClaimsFromASubfolder(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	files := map[string]string{
		buildName:         "rattle_binary(\n    name = \"app\",\n)\n",
		rootModule:        "module(name = \"semver\")\n",
		"semver/BUILD":    bundleBuild,
		"semver/src/a.rt": "a",
		licenceName:       "l",
	}

	for name, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(path), 0o750)
		if err != nil {
			t.Fatal(err)
		}

		err = os.WriteFile(path, []byte(body), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	out := t.TempDir()

	err := initman.Bundle(t.Context(), dir, out, "", options())
	if err != nil {
		t.Fatal(err)
	}

	full := filepath.Join(out, initman.ClaimsFile)

	claimed, err := os.ReadFile(full) //nolint:gosec // test temp dir
	if err != nil || !strings.Contains(string(claimed), "\"covers\":\"semver\"") {
		t.Errorf("claims = %s, %v", claimed, err)
	}
}

func TestBundleRefusesExportSubst(t *testing.T) {
	t.Parallel()

	dir := source(t)

	err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.rt export-subst\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	err = initman.Bundle(t.Context(), dir, t.TempDir(), "", options())
	if !errors.Is(err, initman.ErrExportSubst) {
		t.Errorf("err = %v", err)
	}
}

func TestBundleWritesNoticeForGPL(t *testing.T) {
	t.Parallel()

	opts := options()
	opts.License = "GPL-3.0-only"

	err := initman.Bundle(t.Context(), source(t), t.TempDir(), "", opts)
	if !errors.Is(err, initman.ErrNoDate) {
		t.Fatalf("err = %v", err)
	}

	out := t.TempDir()

	err = initman.Bundle(t.Context(), source(t), out, "2026-12-21", opts)
	if err != nil {
		t.Fatal(err)
	}

	if got := entries(t, out); !slices.Contains(got, initman.NoticeFile) {
		t.Errorf("entries = %v", got)
	}
}

func TestBundleOfOneFolderTakesTheRepositoryLicence(t *testing.T) {
	t.Parallel()

	root, out := t.TempDir(), t.TempDir()
	dir := filepath.Join(root, "one")

	for _, folder := range []string{filepath.Join(root, ".git"), filepath.Join(dir, "src")} {
		err := os.MkdirAll(folder, 0o750)
		if err != nil {
			t.Fatal(err)
		}
	}

	put(t, root, licenceName, "Apache License, Version 2.0")
	put(t, dir, buildName, bundleBuild)
	put(t, dir, srcFile, "a")

	err := initman.Bundle(t.Context(), dir, out, "", options())
	if err != nil {
		t.Fatal(err)
	}

	if got := entries(t, out); !slices.Contains(got, licenceName) {
		t.Errorf("entries = %v", got)
	}
}

func TestBundleOfAPublishedFolderStaysAsReleased(t *testing.T) {
	t.Parallel()

	root, out := t.TempDir(), t.TempDir()
	dir := filepath.Join(root, "one")

	for _, folder := range []string{filepath.Join(root, ".git"), filepath.Join(dir, "src")} {
		err := os.MkdirAll(folder, 0o750)
		if err != nil {
			t.Fatal(err)
		}
	}

	put(t, root, licenceName, "Apache License, Version 2.0")
	put(t, dir, buildName, bundleBuild)
	put(t, dir, srcFile, "a")

	opts := options()
	opts.Released = func(plain *pack.Result) bool { return !plain.Borrowed && len(plain.Archive) > 0 }

	err := initman.Bundle(t.Context(), dir, out, "", opts)
	if err != nil {
		t.Fatal(err)
	}

	if got := entries(t, out); slices.Contains(got, licenceName) {
		t.Errorf("entries = %v", got)
	}
}
