package fetch

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/mod/sumdb/tlog"
)

const tileHeight = 8

func (c *Client) getStatic(ctx context.Context, path string) ([]byte, error) {
	body, err := c.getHub(ctx, path, maxSmall)
	if !errors.Is(err, ErrNetwork) {
		return body, err
	}

	return c.fromCopy(ctx, path, err)
}

// fromCopy reads the static copy for a read that the hub failed with err.
func (c *Client) fromCopy(ctx context.Context, path string, err error) ([]byte, error) {
	copyBody, copyErr := c.getFiles(ctx, path, maxSmall)

	return stoodIn(copyBody, copyErr, err)
}

// stoodIn is what a read comes to when its copy answers, and err is why the hub did not.
func stoodIn(copyBody []byte, copyErr, err error) ([]byte, error) {
	var gone lacking
	// Only the hub's own 404 says that something was never published.
	if errors.As(copyErr, &gone) && !NeverPublished(err) {
		return nil, unanswered(gone)
	}

	if errors.Is(copyErr, ErrRefused) {
		return nil, copyErr
	}

	if copyErr != nil {
		return nil, err
	}

	return copyBody, nil
}

func (c *Client) staticURL(path string) string {
	return strings.TrimRight(c.FilesURL, "/") + path
}

type tileReader struct {
	ctx context.Context //nolint:containedctx // tlog's reader interface has no context
	c   *Client
}

func (tileReader) Height() int { return tileHeight }

func (t tileReader) ReadTiles(tiles []tlog.Tile) ([][]byte, error) {
	out := make([][]byte, 0, len(tiles))

	for _, tile := range tiles {
		data, err := t.c.getFiles(t.ctx, "/log/"+tile.Path(), maxSmall)
		if err != nil {
			return nil, err
		}

		out = append(out, data)
	}

	return out, nil
}

func (tileReader) SaveTiles([]tlog.Tile, [][]byte) {}

// unproven calls a proof tampered only when it was read: one that could not be read says nothing.
func unproven(what string, err error) error {
	switch {
	case errors.Is(err, ErrNetwork):
		return err
	case errors.Is(err, ErrRefused):
		return fmt.Errorf("%w: %s from the static copy: %s", ErrNetwork, what, err.Error())
	default:
		return fmt.Errorf("%w: %s from the static copy: %w", ErrVerify, what, err)
	}
}

func (c *Client) staticProof(
	ctx context.Context,
	index int64,
	point checkpoint,
) (tlog.RecordProof, error) {
	proof, err := tlog.ProveRecord(
		point.Size,
		index,
		tlog.TileHashReader(tlog.Tree{N: point.Size, Hash: point.Root}, tileReader{ctx: ctx, c: c}),
	)
	if err != nil {
		return nil, unproven("proof", err)
	}

	return proof, nil
}

func (c *Client) staticConsistency(
	ctx context.Context,
	old, point checkpoint,
) (tlog.TreeProof, error) {
	proof, err := tlog.ProveTree(
		point.Size,
		old.Size,
		tlog.TileHashReader(tlog.Tree{N: point.Size, Hash: point.Root}, tileReader{ctx: ctx, c: c}),
	)
	if err != nil {
		return nil, unproven("consistency", err)
	}

	return proof, nil
}
