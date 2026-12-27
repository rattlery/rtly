package initman_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/pack"
)

const (
	marenGeometry = "github.com/maren-k/geometry"
	githubHost    = "github"
	gitlabHost    = "gitlab"
	gitInit       = "init"
	gitAdd        = "add"
	gitOrigin     = "origin"
	gitRemote     = "remote"
)

func project(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()

	for name, body := range map[string]string{"src/a.rt": "a", "b.rt": "bb", ".env": "x"} {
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

func options() *initman.Options {
	return &initman.Options{
		Newest:      nil,
		Released:    nil,
		Name:        "github.com/Maren-K/geometry",
		Version:     "1.0.0",
		Description: "Plane geometry",
		License:     "Apache-2.0",
		Toolchain:   "sha256:3a69602cbbcfee15125c1b9cb9fac5641c5845fc4d87d48b7c32155366984bc9",
		Host:        "",
		Notes:       nil,
		CI:          false,
		Prebuilt:    false,
		Keywords:    nil,
	}
}

func TestWriteIsAccepted(t *testing.T) {
	t.Parallel()

	dir := project(t)

	out, err := initman.Write(t.Context(), dir, options())
	if err != nil {
		t.Fatal(err)
	}

	disk, err := os.ReadFile(filepath.Join(dir, pack.ManifestFile)) //nolint:gosec // test temp dir
	if err != nil || !bytes.Equal(disk, out) {
		t.Fatalf("file differs: %v", err)
	}

	man, code := manifest.Parse(disk)
	if code != "" {
		t.Fatalf("core refuses: %v", code)
	}

	if man.Name != marenGeometry || man.Files[0] != wantSource(t, dir) {
		t.Errorf("manifest %+v", man)
	}

	_, err = pack.Pack(dir)
	if err != nil {
		t.Errorf("pack: %v", err)
	}
}

func TestWriteIsStableOverRewrite(t *testing.T) {
	t.Parallel()

	dir := project(t)

	first, err := initman.Write(t.Context(), dir, options())
	if err != nil {
		t.Fatal(err)
	}

	second, err := initman.Write(t.Context(), dir, options())
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(first, second) {
		t.Error("rewriting changed the manifest")
	}
}

func TestWriteNeedsName(t *testing.T) {
	t.Parallel()

	opts := options()
	opts.Name = ""

	_, err := initman.Write(t.Context(), project(t), opts)
	if err == nil {
		t.Fatal("want an error without a name or git remote")
	}
}

func TestWriteRefusesBadField(t *testing.T) {
	t.Parallel()

	opts := options()
	opts.Version = "1.0"

	_, err := initman.Write(t.Context(), project(t), opts)
	if err == nil {
		t.Fatal("want an error for a bad version")
	}
}

func wantSource(t *testing.T, dir string) manifest.File {
	t.Helper()

	src, err := pack.SourceOf(dir)
	if err != nil {
		t.Fatal(err)
	}

	return manifest.File{Role: "source", Hash: src.Hash, Size: src.Size}
}

func TestKeywordsAreWrittenKeptAndChecked(t *testing.T) {
	t.Parallel()

	dir := project(t)
	opts := options()
	opts.Keywords = initman.ParseKeywords("json, parser")

	_, err := initman.Write(t.Context(), dir, opts)
	if err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, pack.ManifestFile)) //nolint:gosec // test temp dir
	if err != nil {
		t.Fatal(err)
	}

	man, code := manifest.Parse(raw)
	if code != "" || len(man.Keywords) != 2 || man.Keywords[1] != "parser" {
		t.Fatalf("keywords %v, %v", man.Keywords, code)
	}

	again := options()

	err = initman.Infer(t.Context(), dir, again)
	if err != nil || len(again.Keywords) != 2 || again.Keywords[0] != "json" {
		t.Errorf("kept %v, %v", again.Keywords, err)
	}

	bad := options()
	bad.Keywords = []string{"Json"}

	_, err = initman.Write(t.Context(), project(t), bad)
	if err == nil {
		t.Error("an invalid keyword was written")
	}
}
