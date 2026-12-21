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
	body, err := c.get(ctx, c.hub(path), maxSmall)
	if !errors.Is(err, ErrNetwork) {
		return body, err
	}

	copyBody, copyErr := c.get(ctx, c.staticURL(path), maxSmall)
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
		data, err := t.c.get(t.ctx, t.c.staticURL("/log/"+tile.Path()), maxSmall)
		if err != nil {
			return nil, err
		}

		out = append(out, data)
	}

	return out, nil
}

func (tileReader) SaveTiles([]tlog.Tile, [][]byte) {}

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
		return nil, fmt.Errorf("%w: proof from the static copy: %w", ErrVerify, err)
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
		return nil, fmt.Errorf("%w: consistency from the static copy: %w", ErrVerify, err)
	}

	return proof, nil
}
