package fetch

import (
	"context"
	"io"
	"time"
)

// OneHost marks c as New does for a hub that serves its own files.
func OneHost(c *Client) { c.memo.oneHost = true }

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

func SetFilesWait(first, quiet time.Duration) func() {
	oldFirst, oldQuiet := filesWait, stallWait
	filesWait, stallWait = first, quiet

	return func() { filesWait, stallWait = oldFirst, oldQuiet }
}

func ReadAhead(src io.Reader, size int64) ([]byte, error) {
	return readBody(
		context.WithValue(context.Background(), unseenDownload{}, size),
		src,
		MaxArchive,
	)
}

func (c *Client) FetchURL(ctx context.Context, url string, limit int64) ([]byte, error) {
	return c.get(ctx, url, limit)
}

func (c *Client) NameFilesHost(url string) { c.sayFiles(url) }

func (c *Client) FilesOrMirror(ctx context.Context, path string) ([]byte, error) {
	return c.getFiles(ctx, path, maxSmall)
}

func (c *Client) PublisherCheck(ctx context.Context, entry *Entry, want *Want) error {
	return c.checkPublisher(ctx, "", unpinned, entry, want)
}
