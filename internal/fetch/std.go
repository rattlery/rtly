package fetch

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

// ErrNoStd is a files host that has no standard library under the hash.
var ErrNoStd = errors.New("there is no ready-made standard library")

// Std asks the files host for a toolchain's standard library, from byte from on.
func (c *Client) Std(ctx context.Context, sum string, from int64) (*http.Response, error) {
	if c.Offline {
		return nil, fmt.Errorf("%w: rtly is offline", ErrNetwork)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.FilesURL+"/std/"+sum,
		http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNetwork, err)
	}

	if from > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(from, 10)+"-")
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNetwork, err)
	}

	resumed := from > 0 && resp.StatusCode == http.StatusPartialContent
	if resp.StatusCode != http.StatusOK && !resumed {
		_ = resp.Body.Close() //nolint:errcheck // nothing was read

		if resp.StatusCode == http.StatusNotFound {
			return nil, ErrNoStd
		}

		return nil, fmt.Errorf("%w: %s answered %s", ErrNetwork, c.FilesURL, resp.Status)
	}

	return resp, nil
}
