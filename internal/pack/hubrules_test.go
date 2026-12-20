package pack_test

import (
	"bytes"
	"compress/gzip"
	"io"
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
