// Package progress shows how far a download has come on a terminal.
package progress

import (
	"fmt"
	"io"
	"os"
)

const (
	step = 64 << 10
	kib  = 1 << 10
	mib  = 1 << 20
	pct  = 100
)

type reader struct {
	src   io.Reader
	out   io.Writer
	label string
	total int64
	done  int64
	shown int64
}

func Terminal(out io.Writer) bool {
	file, ok := out.(*os.File)
	if !ok {
		return false
	}

	info, err := file.Stat()

	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func Wrap(src io.Reader, out io.Writer, label string, total int64) io.Reader {
	if out == nil {
		return src
	}

	return &reader{src: src, out: out, label: label, total: total, done: 0, shown: 0}
}

func (r *reader) Read(buf []byte) (int, error) {
	count, err := r.src.Read(buf)
	r.done += int64(count)

	switch {
	case err != nil:
		_, _ = fmt.Fprint(r.out, "\r\x1b[2K") //nolint:errcheck // no place to report it
	case r.done-r.shown >= step:
		r.shown = r.done
		_, _ = fmt.Fprintf( //nolint:errcheck // no place to report it
			r.out, "\r%s %s", r.label, r.state(),
		)
	default:
	}

	return count, err //nolint:wrapcheck // the reader passes errors through
}

func (r *reader) state() string {
	if r.total > 0 {
		return fmt.Sprintf("%s of %s (%d%%)", Size(r.done), Size(r.total), r.done*pct/r.total)
	}

	return Size(r.done)
}

// Size is a byte count for people.
func Size(n int64) string {
	if n >= mib {
		return fmt.Sprintf("%.1f MiB", float64(n)/mib)
	}

	return fmt.Sprintf("%d KiB", n/kib)
}
