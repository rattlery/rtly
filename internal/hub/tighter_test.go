package hub_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/rattlery/rtly/internal/hub"
)

func stored(t *testing.T, tar []byte) []byte {
	t.Helper()

	var out bytes.Buffer

	zip, err := gzip.NewWriterLevel(&out, gzip.NoCompression)
	if err != nil {
		t.Fatal(err)
	}

	_, err = zip.Write(tar)
	if err != nil {
		t.Fatal(err)
	}

	err = zip.Close()
	if err != nil {
		t.Fatal(err)
	}

	return out.Bytes()
}

func uploads(t *testing.T, check func(got []byte)) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		file, _, err := req.FormFile("archive")
		if err != nil {
			t.Error(err)

			return
		}

		got, err := io.ReadAll(file)
		if err != nil || req.FormValue("claims") != "{}" ||
			req.FormValue("signature") != "sig" || req.FormValue("folder") != "sub/dir" {
			t.Errorf("fields %v %v", req.MultipartForm.Value, err)
		}

		check(got)
		reply(t, resp, `{"name":"a/b","version":"1.0.0","sha256":"abc","index":7,"url":"u"}`)
	}))
}

func TestPublishPacksTighterOnlyAboveTheLimit(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		size int
		zstd bool
	}{
		"above": {size: 101_000_000, zstd: true},
		"below": {size: 1_000_000, zstd: false},
	} {
		tar := bytes.Repeat([]byte{'a'}, test.size)
		packed := stored(t, tar)

		srv := uploads(t, func(got []byte) {
			if test.zstd {
				unpacksTo(t, got, tar)
			} else if !bytes.Equal(got, packed) {
				t.Errorf("%s: %d bytes sent, not the archive as it was", name, len(got))
			}
		})

		var said notes

		client := &hub.Client{Base: srv.URL, HTTP: srv.Client(), Note: said.add}

		_, err := client.Publish(
			context.Background(), "p", packed, []byte("{}"), "sig", "sub/dir",
		)
		if err != nil || said.has("Packing tighter to fit the upload limit.") != test.zstd {
			t.Errorf("%s: %v, notes %q", name, err, said.lines)
		}

		srv.Close()
	}
}

func unpacksTo(t *testing.T, packed, want []byte) {
	t.Helper()

	opened, err := zstd.NewReader(bytes.NewReader(packed), zstd.WithDecoderMaxWindow(64<<20))
	if err != nil {
		t.Error(err)

		return
	}
	defer opened.Close()

	got, err := io.ReadAll(opened)
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("unpacks to %d bytes, %v", len(got), err)
	}
}

func TestPublishNamesTheSmallerSizeWhenStillTooLarge(t *testing.T) {
	t.Parallel()

	client := &hub.Client{Base: "http://127.0.0.1:1", HTTP: http.DefaultClient}
	claims := bytes.Repeat([]byte{' '}, 100_000_000)

	_, err := client.Publish(
		context.Background(), "p", stored(t, make([]byte, 5_000_000)), claims, "",
	)
	if err == nil || !strings.Contains(err.Error(), "the upload is 1000") {
		t.Fatal(err)
	}
}
