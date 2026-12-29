package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/rattlery/rtly/internal/hub"
)

// ErrNoStd is a files host that has no standard library under the hash.
var ErrNoStd = errors.New("there is no ready-made standard library")

// Std asks for a toolchain's standard library, from byte from on: the files host first, and its
// mirror when that one does not serve.
func (c *Client) Std(ctx context.Context, sum string, from int64) (*http.Response, error) {
	if c.Offline {
		return nil, fmt.Errorf("%w: rtly is offline", ErrNetwork)
	}

	path := "/std/" + sum
	files := c.staticURL(path)

	if c.filesAlone(ctx) {
		return c.stdFrom(ctx, files, from, stallWait)
	}

	var filesErr error

	if !c.memo.filesAway.Load() {
		resp, err := c.stdFrom(ctx, files, from, filesWait)
		if !mirrored(ctx, err, MaxArchive) {
			return resp, err
		}

		if !errors.As(err, new(absent)) {
			c.filesFailed(files)
		}

		filesErr = err
	}

	resp, err := c.stdFrom(ctx, c.mirrorURL(path), from, stallWait)

	switch {
	case err == nil:
		c.sayMirrored()

		return resp, nil
	case errors.As(filesErr, new(absent)):
		return nil, filesErr
	case ctx.Err() != nil:
		return nil, err
	default:
		return c.stdFrom(ctx, files, from, stallWait)
	}
}

// StdCut tells whether a download from url that broke off can go on from the mirror.
func (c *Client) StdCut(url string) bool {
	if c.MirrorURL == "" || !c.onFiles(url) || c.memo.filesAway.Load() {
		return false
	}

	c.filesFailed(url)

	return true
}

// stdFrom waits up to first for the answer to start.
func (c *Client) stdFrom(
	ctx context.Context, url string, from int64, first time.Duration,
) (*http.Response, error) {
	ctx, stop := context.WithCancelCause(ctx)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		stop(nil)

		return nil, fmt.Errorf("%w: %w", ErrNetwork, err)
	}

	if from > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(from, 10)+"-")
	}

	// A host that goes quiet must not hang the command. Each byte read starts the wait again.
	timer := time.AfterFunc(first, func() { stop(context.DeadlineExceeded) })

	resp, err := c.httpClient().Do(req)
	if err != nil {
		timer.Stop()
		stop(nil)

		return nil, fmt.Errorf("%w: %w", ErrNetwork, err)
	}

	timer.Reset(stallWait)

	resumed := from > 0 && resp.StatusCode == http.StatusPartialContent
	if resp.StatusCode != http.StatusOK && !resumed {
		_ = resp.Body.Close() //nolint:errcheck // nothing was read

		timer.Stop()
		stop(nil)

		failed := fmt.Errorf("%w: %s answered %s", ErrNetwork, hub.Host(url), resp.Status)

		switch resp.StatusCode {
		case http.StatusNotFound:
			return nil, absent{ErrNoStd}
		case http.StatusForbidden:
			return nil, barred{failed}
		default:
			return nil, failed
		}
	}

	resp.Body = stdBody{
		body: resp.Body, timer: timer, Closer: resp.Body, stop: stop,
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
