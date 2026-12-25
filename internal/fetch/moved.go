package fetch

import (
	"context"
	"fmt"

	"github.com/rattlery/core/move"
)

type freshUpload struct{}

// FreshUpload marks the check of an upload made now, which no move record can rename.
func FreshUpload(ctx context.Context) context.Context {
	return context.WithValue(ctx, freshUpload{}, true)
}

func (c *Client) checkMove(
	ctx context.Context, want *Want, entryName string, point checkpoint,
) error {
	if ctx.Value(freshUpload{}) != nil || entryName == want.Spec.Full() {
		return nil
	}

	if want.Spec.Moved == 0 {
		spec := want.Spec
		spec.Version = want.Version

		row, err := c.pickRow(ctx, spec)
		if err != nil {
			return err
		}

		want.Spec.Signed, want.Spec.Moved = row.Signed, row.Moved
	}

	if want.Spec.Moved == 0 {
		return nil
	}

	line, err := c.moveLine(ctx, want, point)
	if err != nil {
		return err
	}

	if line.From != "" || line.To != "github.com" {
		return Fail(ErrRefused,
			want.Spec.Full()+" was moved in a way this rtly does not know: run rtly self update")
	}

	if line.Apply(want.Spec.SignedName()) != want.Spec.Full() {
		return fmt.Errorf("%w: the log does not move %s to %s",
			ErrVerify, want.Spec.SignedName(), want.Spec.Full())
	}

	return nil
}

func (c *Client) moveLine(
	ctx context.Context, want *Want, point checkpoint,
) (move.Line, error) {
	index := want.Spec.Moved
	if kept, found := c.memo.moves.Load(index); found {
		if line, ok := kept.(move.Line); ok {
			return line, nil
		}
	}

	at := *want
	at.Index = index

	// Offline, the entry is held against the checkpoint saved with its own proof.
	if !c.Offline {
		err := point.covers(&at)
		if err != nil {
			return move.Line{}, err
		}
	}

	raw, err := c.logLine(ctx, index, point)
	if err != nil {
		return move.Line{}, err
	}

	line, err := move.Parse(raw)
	if err != nil {
		return move.Line{}, fmt.Errorf("%w: log entry %d: %w", ErrVerify, index, err)
	}

	c.memo.moves.Store(index, line)

	return line, nil
}
