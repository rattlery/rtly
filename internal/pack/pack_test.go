package pack_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/core/envfile"
	"github.com/rattlery/rtly/internal/pack"
)

const manifestJSON = `{"cache_key":"sha256:17bfb3853294a5bf6eb7945706620c1c4beb6af46458188f5b5183e369f` +
	`d4a02","deps":[],"description":"Plane geometry with proofs","files":[{"hash":"sh` +
	`a256:41cf6794ba4200b839c53531555f0f3998df4cbb01a4d5cb0b94e3ca5e23947d","role":"` +
	`source","size":91204}],"format":1,"license":"Apache-2.0","name":"github.com/acme/geometry","` +
	`toolchain":"sha256:0db3de82a739e43a2b560d166d037c3c0061601bb194866eb79b2c87045d0` +
	`0f2","version":"1.4.0"}`

const (
	skipped  = "skip"
	rootFile = "a.txt"
)

func project(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()

	for name, body := range map[string]string{
		pack.ManifestFile: manifestJSON, srcB: "b", srcA: "a", rootFile: "a",
		".git/config": skipped, ".env": skipped, "src/.hidden/x": skipped,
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

func TestPackShipsEnvFolderOnly(t *testing.T) {
	t.Parallel()

	dir := project(t)

	for _, name := range []string{
		envfile.Path, ".devcontainer/rtly/scripts/.seed", ".devcontainer/devcontainer.json",
		".devcontainer/other/x", ".devcontainer/rtlyx", ".devcontainer/rtly/clone/.git/config", "src/.devcontainer/rtly/x",
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(path), 0o750)
		if err == nil {
			err = os.WriteFile(path, []byte("{}"), 0o600)
		}

		if err != nil {
			t.Fatal(err)
		}
	}

	got, err := pack.Pack(dir)
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		envfile.Path,
		".devcontainer/rtly/scripts/.seed",
		rootFile,
		"rattlery.json",
		srcA,
		srcB,
	}
	slices.Sort(want)

	found := names(t, got.Archive)
	slices.Sort(found)

	if !slices.Equal(found, want) {
		t.Errorf("names = %v, want %v", found, want)
	}
}

func names(t *testing.T, archive []byte) []string {
	t.Helper()

	zipReader, err := gzip.NewReader(bytes.NewReader(archive))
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

		if hdr.ModTime.Unix() > 0 || hdr.Uid != 0 || hdr.Mode != 0o644 {
			t.Errorf("header %+v", hdr)
		}

		got = append(got, hdr.Name)
	}
}

func TestPackHasNoSizeCap(t *testing.T) {
	t.Parallel()

	dir := project(t)
	big := make([]byte, 21<<20)

	_, err := rand.Read(big)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(filepath.Join(dir, "big.bin"), big, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	got, err := pack.Pack(dir)
	if err != nil || len(got.Archive) <= 20<<20 {
		t.Errorf("archive %d bytes, err %v", len(got.Archive), err)
	}
}

func TestPackDeterministic(t *testing.T) {
	t.Parallel()

	dir := project(t)

	first, err := pack.Pack(dir)
	if err != nil {
		t.Fatal(err)
	}

	later := time.Now().Add(time.Hour)

	err = os.Chtimes(filepath.Join(dir, rootFile), later, later)
	if err != nil {
		t.Fatal(err)
	}

	second, err := pack.Pack(dir)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(first.Archive, second.Archive) {
		t.Error("archive changed with the file time")
	}

	if first.Name != "github.com/acme/geometry" || first.Version != "1.4.0" {
		t.Errorf("name %q version %q", first.Name, first.Version)
	}

	want := []string{rootFile, "rattlery.json", srcA, srcB}
	if got := names(t, first.Archive); !slices.Equal(got, want) {
		t.Errorf("names = %v, want %v", got, want)
	}

	if len(first.Files) != len(want) {
		t.Errorf("files = %v", first.Files)
	}
}

func TestPackNoManifest(t *testing.T) {
	t.Parallel()

	_, err := pack.Pack(t.TempDir())
	if !errors.Is(err, pack.ErrNoManifest) {
		t.Errorf("err = %v", err)
	}
}

func TestPackBadManifestNamesTheField(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	err := os.WriteFile(
		filepath.Join(dir, pack.ManifestFile),
		[]byte(`{"format":1,"name":"a/b"}`),
		0o600,
	)
	if err != nil {
		t.Fatal(err)
	}

	_, err = pack.Pack(dir)
	if err == nil || !strings.Contains(err.Error(), "cache_key") ||
		!strings.Contains(err.Error(), "version") {
		t.Fatalf("got %v", err)
	}
}

func TestPackSaysToRenameAManifestSpelledAnotherWay(t *testing.T) {
	t.Parallel()

	dir := project(t)

	err := os.Rename(filepath.Join(dir, pack.ManifestFile), filepath.Join(dir, "Rattlery.json"))
	if err != nil {
		t.Fatal(err)
	}

	_, err = pack.Pack(dir)
	if !errors.Is(err, pack.ErrSpelled) ||
		!strings.Contains(err.Error(), "rename Rattlery.json to rattlery.json") {
		t.Errorf("got %v", err)
	}
}

func TestPackNamesDotFilesOfTheEnvFolder(t *testing.T) {
	t.Parallel()

	dir := project(t)

	for _, name := range []string{envfile.Path, ".devcontainer/rtly/.env", ".devcontainer/rtly/a/.b/c"} {
		path := filepath.Join(dir, filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(path), 0o750)
		if err == nil {
			err = os.WriteFile(path, []byte("{}"), 0o600)
		}

		if err != nil {
			t.Fatal(err)
		}
	}

	notes := strings.Join(pack.Notes(dir), "\n")

	for _, want := range []string{"put no secrets in them", ".devcontainer/rtly/.env", ".devcontainer/rtly/a/.b/c"} {
		if !strings.Contains(notes, want) {
			t.Error(want, notes)
		}
	}

	if strings.Contains(notes, envfile.Path) {
		t.Error(notes)
	}
}
