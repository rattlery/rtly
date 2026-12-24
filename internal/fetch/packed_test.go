package fetch_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func zst(t *testing.T, data []byte) []byte {
	t.Helper()

	var out bytes.Buffer

	packer, err := zstd.NewWriter(&out)
	if err != nil {
		t.Fatal(err)
	}

	_, err = packer.Write(data)
	if err != nil {
		t.Fatal(err)
	}

	err = packer.Close()
	if err != nil {
		t.Fatal(err)
	}

	return out.Bytes()
}

func TestABadPackedCopyEndsInThePlainTar(t *testing.T) {
	t.Parallel()

	tar := fetchtest.TarWith(t, "module lib\n"+strings.Repeat("-- text\n", 1<<14))
	good := zst(t, tar)

	for name, test := range map[string]struct {
		packed []byte
		hits   int64
	}{
		"good":        {packed: good, hits: 1},
		"none":        {packed: nil, hits: 1},
		"gone":        {packed: []byte{}, hits: 2},
		"wrong bytes": {packed: zst(t, append([]byte("x"), tar...)), hits: 2},
		"bomb":        {packed: zst(t, make([]byte, 256<<20)), hits: 2},
		"cut short":   {packed: good[:len(good)/2], hits: 2},
		"damaged":     {packed: append(bytes.Clone(good[:len(good)-8]), make([]byte, 8)...), hits: 2},
		"trailing":    {packed: append(bytes.Clone(good), "more"...), hits: 2},
		"not zstd":    {packed: []byte("a page"), hits: 2},
	} {
		served := fetchtest.New(t, "ann", "lib", map[string][]byte{"1.0.0": tar})
		if test.packed != nil {
			served.Packed[served.Sum] = test.packed
		}

		var warned bytes.Buffer

		client := served.Client()
		client.Warnings = &warned
		client.CacheDir = t.TempDir()

		got, err := client.Fetch(context.Background(), t.TempDir(), "github.com/ann/lib@1.0.0")
		if err != nil || !bytes.Equal(got.Data, tar) || served.ArchiveHits.Load() != test.hits {
			t.Errorf(
				"%s: %d bytes, %d requests, %v",
				name,
				len(got.Data),
				served.ArchiveHits.Load(),
				err,
			)
		}

		if strings.Contains(warned.String(), "zstd") ||
			strings.Contains(warned.String(), "archive") {
			t.Errorf("%s: warned %q", name, warned.String())
		}
	}
}

func TestAPackedCopyNeverStandsInForABadTar(t *testing.T) {
	t.Parallel()

	served := fetchtest.New(t, "ann", "lib", map[string][]byte{"1.0.0": fetchtest.Tar(t)})
	served.Packed[served.Sum] = zst(t, []byte("other bytes"))
	served.Mutate = func(path string, body []byte) []byte {
		if path == "/a/"+served.Sum {
			return []byte("wrong too")
		}

		return body
	}

	_, err := served.Client().Fetch(context.Background(), t.TempDir(), "github.com/ann/lib@1.0.0")
	if !errors.Is(err, fetch.ErrVerify) {
		t.Fatal(err)
	}
}
