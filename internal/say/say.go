// Package say prints to a terminal stream.
package say

import (
	"fmt"
	"io"
)

func Printf(out io.Writer, format string, args ...any) {
	_, _ = fmt.Fprintf(out, format, args...) //nolint:errcheck // no place to report it
}
