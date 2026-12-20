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

func (c *Client) PublisherCheck(ctx context.Context, entry *Entry, want *Want) error {
	return c.checkPublisher(ctx, entry, want)
}
