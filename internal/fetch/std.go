package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// ErrNoStd is a files host that has no standard library under the hash.
var ErrNoStd = errors.New("there is no ready-made standard library")

// Std asks the files host for a toolchain's standard library, from byte from on.
func (c *Client) Std(ctx context.Context, sum string, from int64) (*http.Response, error) {
	if c.Offline {
		return nil, fmt.Errorf("%w: rtly is offline", ErrNetwork)
	}

	ctx, stop := context.WithCancelCause(ctx)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.FilesURL+"/std/"+sum,
		http.NoBody)
	if err != nil {
		stop(nil)

		return nil, fmt.Errorf("%w: %w", ErrNetwork, err)
	}

	if from > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(from, 10)+"-")
	}

	// A host that goes quiet must not hang the command. Each byte read starts the wait again.
	timer := time.AfterFunc(stallWait, func() { stop(context.DeadlineExceeded) })

	resp, err := c.httpClient().Do(req)
	if err != nil {
		timer.Stop()
		stop(nil)

		return nil, fmt.Errorf("%w: %w", ErrNetwork, err)
	}

	resumed := from > 0 && resp.StatusCode == http.StatusPartialContent
	if resp.StatusCode != http.StatusOK && !resumed {
		_ = resp.Body.Close() //nolint:errcheck // nothing was read

		timer.Stop()
		stop(nil)

		if resp.StatusCode == http.StatusNotFound {
			return nil, ErrNoStd
		}

		return nil, fmt.Errorf("%w: %s answered %s", ErrNetwork, c.FilesURL, resp.Status)
	}

	resp.Body = stdBody{
		stall: stall{body: resp.Body, timer: timer}, Closer: resp.Body, stop: stop,
	}

	return resp, nil
}

type stdBody struct {
	stall
	io.Closer

	stop context.CancelCauseFunc
}

func (b stdBody) Close() error {
	b.timer.Stop()
	defer b.stop(nil)

	return b.Closer.Close() //nolint:wrapcheck // hands on the body's error
}
