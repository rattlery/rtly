package pack_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/pack"
)

func TestPackPassesHubRules(t *testing.T) {
	t.Parallel()

	res, err := pack.Pack(project(t))
	if err != nil {
		t.Fatal(err)
	}

	reader := bytes.NewReader(res.Archive)

	zipReader, err := gzip.NewReader(reader)
	if err != nil {
		t.Fatal(err)
	}

	zipReader.Multistream(false)

	raw, err := io.ReadAll(zipReader)
	if err != nil {
		t.Fatal(err)
	}

	if reader.Len() != 0 {
		t.Error("more than one gzip member or trailing bytes")
	}

	hash, stats, err := archive.Validate(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("hub refuses the tar: %v", err)
	}

	if hash == "" || stats.Entries < 4 {
		t.Errorf("hash %q stats %+v", hash, stats)
	}

	_, code := manifest.Parse([]byte(manifestJSON))
	if code != "" {
		t.Errorf("manifest: %v", code)
	}
}

func TestPackStatesTheSourceHash(t *testing.T) {
	t.Parallel()

	res, err := pack.Pack(project(t))
	if err != nil {
		t.Fatal(err)
	}

	zipReader, err := gzip.NewReader(bytes.NewReader(res.Archive))
	if err != nil {
		t.Fatal(err)
	}

	raw, err := io.ReadAll(zipReader)
	if err != nil {
		t.Fatal(err)
	}

	source, err := archive.SourceHash(raw)
	if err != nil || source != res.Source {
		t.Fatalf("archive gives %+v %v, pack says %+v", source, err, res.Source)
	}

	man, code := manifest.Parse(manifestOf(t, raw))
	if code != "" {
		t.Fatal(code)
	}

	statesRight(t, &man, source)
}

func statesRight(t *testing.T, man *manifest.Manifest, source archive.Source) {
	t.Helper()

	got := man.Files[0]
	if got.Hash != source.Hash || got.Size != source.Size {
		t.Errorf("manifest says %+v, archive has %+v", got, source)
	}

	key, code := manifest.CacheKey(*man)
	if code != "" || key != man.CacheKey {
		t.Errorf("cache key %q, want %q (%v)", man.CacheKey, key, code)
	}
}

func manifestOf(t *testing.T, raw []byte) []byte {
	t.Helper()

	dir := t.TempDir() + "/out"

	_, err := archive.Extract(bytes.NewReader(raw), int64(len(raw)), manifest.Hash(raw), dir)
	if err != nil {
		t.Fatal(err)
	}

	full := filepath.Join(dir, pack.ManifestFile)

	data, err := os.ReadFile(full) //nolint:gosec // own temp folder
	if err != nil {
		t.Fatal(err)
	}

	return data
}
