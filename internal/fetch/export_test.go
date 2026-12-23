package fetch

import (
	"context"
	"time"
)

func SetSmallWait(wait time.Duration) func() {
	old := smallWait
	smallWait = wait

	return func() { smallWait = old }
}

func SetHubWait(wait time.Duration) func() {
	old := hubWait
	hubWait = wait

	return func() { hubWait = old }
}

func (c *Client) FetchURL(ctx context.Context, url string, limit int64) ([]byte, error) {
	return c.get(ctx, url, limit)
}

func (c *Client) PublisherCheck(ctx context.Context, entry *Entry, want *Want) error {
	return c.checkPublisher(ctx, entry, want)
}
