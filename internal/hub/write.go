package hub

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

type tracked struct {
	io.ReadCloser

	moved func()
	end   func()
}

func (t tracked) Read(buf []byte) (int, error) {
	count, err := t.ReadCloser.Read(buf)
	t.moved()

	if err != nil {
		t.end()
	}

	return count, err //nolint:wrapcheck // io.EOF has to stay bare
}

// track calls moved whenever the transport takes more of the body, and closes sent at its end.
func track(req *http.Request, sent chan struct{}, moved func()) {
	end := sync.OnceFunc(func() { close(sent) })
	wrap := func(body io.ReadCloser) io.ReadCloser {
		return tracked{ReadCloser: body, moved: moved, end: end}
	}
	again := req.GetBody
	req.Body = wrap(req.Body)
	req.GetBody = func() (io.ReadCloser, error) {
		body, err := again()
		if err != nil {
			return nil, fmt.Errorf("read the upload again: %w", err)
		}

		return wrap(body), nil
	}
}

func (c *Client) noteWait(path string, size int, sent <-chan struct{}) func() {
	if c.Note == nil {
		return func() {}
	}

	done := make(chan struct{})
	ended := make(chan struct{})
	host := Host(c.Base)

	go func() {
		defer close(ended)

		select {
		case <-time.After(cmp.Or(c.NoteAfter, noteAfter)):
		case <-done:
			return
		}

		if path == publishPath {
			select {
			case <-sent:
			default:
				c.Note(fmt.Sprintf("Still uploading %d MB to %s ...",
					(size+megabyte-1)/megabyte, host))
			}

			select {
			case <-sent:
			case <-done:
				return
			}
		}

		c.Note("Waiting for " + host + " to answer ...")
		<-done
	}()

	return func() {
		close(done)
		<-ended
	}
}

func (c *Client) lost(
	ctx context.Context, err error, path string, write, connected bool,
) *NetworkError {
	cause := context.Cause(ctx)
	if cause != nil {
		err = cause
	}

	failure := Unreachable(c.Base, err)

	switch {
	case !write:
	case !connected:
		failure.Msg += ". Nothing was sent" + outcomeOf(path, ", so nothing was published", "")
	default:
		failure.MayHaveArrived = true
		failure.Msg = fmt.Sprintf("no answer from %s (%s): %s", Host(c.Base), Reason(err),
			outcomeOf(path, "the publish may have arrived", "the change may have been made"))
	}

	return failure
}

// unsurePublish is nil unless something other than the hub may have answered for a publish.
func (c *Client) unsurePublish(path string, resp *http.Response, data []byte) error {
	status := resp.StatusCode
	failed := status >= http.StatusInternalServerError
	garbled := status < http.StatusMultipleChoices && (IsHTML(resp.Header) || !json.Valid(data))

	if path != publishPath || reply(data).code != "" || !failed && !garbled {
		return nil
	}

	return &NetworkError{
		Err: fmt.Errorf("%w %d", errServer, status),
		Msg: fmt.Sprintf("%s answered %d without the hub's own reply: the publish may have arrived",
			Host(c.Base), status),
		MayHaveArrived: true,
	}
}

func outcomeOf(path, publish, other string) string {
	if path == publishPath {
		return publish
	}

	return other
}
