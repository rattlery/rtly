package fetch

import (
	"context"
	"errors"
	"net/url"
	"strconv"
)

func (c *Client) Package(ctx context.Context, full string) ([]byte, error) {
	body, err := c.get(ctx, c.hub("/v0/packages/"+full), maxClaims)
	if errors.As(err, new(absent)) && errors.Is(err, ErrRefused) {
		err = missing{err}
	}

	return body, err
}

func (c *Client) Search(ctx context.Context, query string, page int) ([]byte, error) {
	path := "/v0/search?q=" + url.QueryEscape(query)
	if page > 1 {
		path += "&page=" + strconv.Itoa(page)
	}

	return c.get(ctx, c.hub(path), maxSmall)
}

func (c *Client) Publisher(ctx context.Context, owner string) ([]byte, error) {
	return c.get(ctx, c.hub("/v0/publishers/"+owner), maxClaims)
}
