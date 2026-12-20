// Package fetch resolves, downloads, verifies and unpacks packages from the hub.
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/hubkeys"
)

const (
	DefaultFilesURL = "https://files.rattlery.com"
	MaxArchive      = 20 << 20
	maxSmall        = 1 << 20
	timeout         = 60 * time.Second
)

type Client struct {
	HTTP     *http.Client
	HubURL   string
	FilesURL string
	Keys     hubkeys.Keys
}

func New(hubURL string) (*Client, error) {
	keys, err := hubkeys.Load()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrVerify, err)
	}

	files := os.Getenv("RTLY_FILES")
	if files == "" {
		files = DefaultFilesURL
	}

	return &Client{HTTP: nil, HubURL: hubURL, FilesURL: files, Keys: keys}, nil
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}

	return &http.Client{Transport: nil, CheckRedirect: nil, Jar: nil, Timeout: timeout}
}

func (c *Client) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUsage, err)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, Fail(ErrNetwork, hub.Unreachable(url, err).Error())
	}

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	closeErr := resp.Body.Close()
	status := resp.StatusCode

	switch {
	case status >= http.StatusInternalServerError:
		return nil, Fail(ErrNetwork, hub.ServerProblem(status))
	case status == http.StatusNotFound:
		return nil, Fail(ErrRefused, "the package or version does not exist on the hub (404)")
	case status == http.StatusTooManyRequests:
		return nil, Fail(ErrRefused, hub.BusyMessage(resp.Header.Get("Retry-After")))
	case status != http.StatusOK:
		return nil, Fail(
			ErrRefused,
			fmt.Sprintf("the hub answered %d for %s", status, hub.Host(url)),
		)
	}

	err = errors.Join(readErr, closeErr)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNetwork, err)
	}

	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrVerify, url, limit)
	}

	return body, nil
}

func (c *Client) hub(path string) string { return strings.TrimRight(c.HubURL, "/") + path }

func (c *Client) archiveURL(hexSum string) string {
	return strings.TrimRight(c.FilesURL, "/") + "/a/" + hexSum
}
