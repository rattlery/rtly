package hub

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"mime/multipart"

	"github.com/klauspost/compress/zstd"
)

// The hub reads windows of up to 128 MiB. This one keeps its memory for an upload low.
const uploadWindow = 64 << 20

type uploadForm struct {
	signature string
	folder    string
	claims    []byte
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (f *uploadForm) with(archive []byte) ([]byte, string, error) {
	var buf bytes.Buffer

	writer := multipart.NewWriter(&buf)

	field, err := writer.CreateFormFile("archive", "archive.tar.gz")
	if err != nil {
		return nil, "", fmt.Errorf("build upload: %w", err)
	}

	_, err = field.Write(archive)
	if err != nil {
		return nil, "", fmt.Errorf("build upload: %w", err)
	}

	for _, part := range [][2]string{
		{"claims", string(f.claims)}, {"signature", f.signature}, {"folder", f.folder},
	} {
		if part[1] == "" && part[0] != "claims" {
			continue
		}

		err = writer.WriteField(part[0], part[1])
		if err != nil {
			return nil, "", fmt.Errorf("build upload: %w", err)
		}
	}

	err = writer.Close()
	if err != nil {
		return nil, "", fmt.Errorf("build upload: %w", err)
	}

	return buf.Bytes(), writer.FormDataContentType(), nil
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (c *Client) smaller(
	form *uploadForm, archive, body []byte, kind string,
) ([]byte, string) {
	if c.Note != nil {
		c.Note("Packing tighter to fit the upload limit.")
	}

	repacked, err := tighter(archive)
	if err != nil {
		return body, kind
	}

	packed, packedKind, err := form.with(repacked)
	if err != nil || len(packed) >= len(body) {
		return body, kind
	}

	return packed, packedKind
}

func tighter(packed []byte) ([]byte, error) {
	zip, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, fmt.Errorf("pack tighter: %w", err)
	}

	var out bytes.Buffer

	packer, err := zstd.NewWriter(
		&out,
		zstd.WithEncoderLevel(zstd.SpeedBestCompression),
		zstd.WithWindowSize(uploadWindow),
	)
	if err != nil {
		return nil, fmt.Errorf("pack tighter: %w", err)
	}

	_, err = io.Copy(packer, zip) //nolint:gosec // the user's own archive

	err = errors.Join(err, packer.Close(), zip.Close())
	if err != nil {
		return nil, fmt.Errorf("pack tighter: %w", err)
	}

	return out.Bytes(), nil
}
