package fetch

import (
	"context"
	"net/url"
)

func (c *Client) Package(ctx context.Context, full string) ([]byte, error) {
	return c.get(ctx, c.hub("/v0/packages/"+full), maxClaims)
}

func (c *Client) Search(ctx context.Context, query string) ([]byte, error) {
	return c.get(ctx, c.hub("/v0/search?q="+url.QueryEscape(query)), maxSmall)
}
