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

func source(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()

	for name, body := range map[string]string{
		buildName: bundleBuild, "MODULE.bazel": "module(name = \"semver\")\n", "WORKSPACE": "w",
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

	err := initman.Bundle(t.Context(), dir, out, "", "", options())
	if err != nil {
		t.Fatal(err)
	}

	want := []string{buildName, licenceName, "rattlery.json", srcFile}
	if got := entries(t, out); !slices.Equal(got, want) {
		t.Errorf("entries = %v, want %v", got, want)
	}

	full := filepath.Join(out, initman.ClaimsFile)

	claimed, err := os.ReadFile(full) //nolint:gosec // test temp dir
	if err != nil || !strings.Contains(string(claimed), "memory safe") ||
		strings.Contains(string(claimed), `"status":"proved"`) {
		t.Errorf("claims = %s, %v", claimed, err)
	}

	_, err = os.Stat(filepath.Join(dir, "MODULE.bazel"))
	if err != nil {
		t.Errorf("the source folder changed: %v", err)
	}
}

func TestBundlePrebuiltSkipsTheSourceCheck(t *testing.T) {
	t.Parallel()

	opts := options()
	opts.Prebuilt = true
	out := t.TempDir()

	err := initman.Bundle(t.Context(), source(t), out, "", "", opts)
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
		"MODULE.bazel":    "module(name = \"semver\")\n",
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

	err := initman.Bundle(t.Context(), dir, out, "", "", options())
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

	err = initman.Bundle(t.Context(), dir, t.TempDir(), "", "", options())
	if !errors.Is(err, initman.ErrExportSubst) {
		t.Errorf("err = %v", err)
	}
}

func TestBundleWritesNoticeForGPL(t *testing.T) {
	t.Parallel()

	opts := options()
	opts.License = "GPL-3.0-only"

	err := initman.Bundle(t.Context(), source(t), t.TempDir(), "", "", opts)
	if !errors.Is(err, initman.ErrNoDate) {
		t.Fatalf("err = %v", err)
	}

	out := t.TempDir()

	err = initman.Bundle(t.Context(), source(t), out, "2026-12-21", "", opts)
	if err != nil {
		t.Fatal(err)
	}

	if got := entries(t, out); !slices.Contains(got, initman.NoticeFile) {
		t.Errorf("entries = %v", got)
	}
}
