package fetch_test

import (
	"bytes"
	"context"
	"testing"
	"testing/fstest"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestManifestHashReadsThePublishedManifest(t *testing.T) {
	t.Parallel()

	const stated = "{\"format\":1}\n"

	var packed bytes.Buffer

	err := archive.Write(&packed, fstest.MapFS{"rattlery.json": mapFile(stated, 0)})
	if err != nil {
		t.Fatal(err)
	}

	hub := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: packed.Bytes()})
	spec := fetch.Spec{Owner: "github.com/acme", Name: "lib", Version: v100}

	got, err := hub.Client().ManifestHash(context.Background(), t.TempDir(), spec)
	if err != nil {
		t.Fatal(err)
	}

	if want := manifest.Hash([]byte(stated)); got != want {
		t.Fatal(got, want)
	}
}
