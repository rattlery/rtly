package fetch

import (
	"bufio"
	"context"
	"fmt"
	"io"

	"github.com/klauspost/compress/zstd"
)

const (
	zstdMagic = "\x28\xb5\x2f\xfd"
	maxWindow = 128 << 20
)

type packedCopy struct{}

func takePacked(ctx context.Context, size int64) context.Context {
	if size <= 0 {
		size = MaxArchive
	}

	return context.WithValue(ctx, packedCopy{}, size)
}

func readBody(ctx context.Context, src io.Reader, limit int64) ([]byte, error) {
	if ahead, early := ctx.Value(unseenDownload{}).(int64); early {
		limit = min(limit, ahead)
	}

	most, takes := ctx.Value(packedCopy{}).(int64)
	if !takes {
		return io.ReadAll(io.LimitReader(src, limit+1)) //nolint:wrapcheck // worded by the caller
	}

	ahead := bufio.NewReader(src)

	start, err := ahead.Peek(len(zstdMagic))
	if err != nil || string(start) != zstdMagic {
		return io.ReadAll(io.LimitReader(ahead, limit+1)) //nolint:wrapcheck // worded by the caller
	}

	opened, err := zstd.NewReader(
		ahead,
		zstd.WithDecoderConcurrency(1),
		zstd.WithDecoderLowmem(true),
		zstd.WithDecoderMaxWindow(maxWindow),
	)
	if err != nil {
		return nil, fmt.Errorf("zstd: %w", err)
	}
	defer opened.Close()

	data, err := io.ReadAll(io.LimitReader(opened, most+1))
	if err != nil {
		return nil, fmt.Errorf("zstd: %w", err)
	}

	return data, nil
}
