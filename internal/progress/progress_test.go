package progress_test

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/progress"
)

func TestWrapShowsTheCountAndClearsTheLine(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer

	data := strings.Repeat("x", 200<<10)

	got, err := io.ReadAll(
		progress.Wrap(strings.NewReader(data), &out, "Downloading", int64(len(data))),
	)
	if err != nil || len(got) != len(data) {
		t.Fatalf("read %d bytes, err %v", len(got), err)
	}

	text := out.String()
	if !strings.Contains(text, "Downloading") || !strings.Contains(text, "%)") ||
		!strings.HasSuffix(text, "\r\x1b[2K") {
		t.Fatalf("progress %q", text)
	}
}

func TestWrapWithoutAWriterIsSilentAndSameReader(t *testing.T) {
	t.Parallel()

	src := strings.NewReader("abc")
	if progress.Wrap(src, nil, "x", 3) != io.Reader(src) {
		t.Fatal("a nil writer must hand back the reader itself")
	}
}

func TestTerminalIsFalseForABuffer(t *testing.T) {
	t.Parallel()

	if progress.Terminal(new(bytes.Buffer)) {
		t.Fatal("a buffer is not a terminal")
	}
}
