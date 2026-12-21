package fetch

import (
	"context"

	"github.com/rattlery/rtly/internal/lock"
)

func (c *Client) Info(ctx context.Context, dir, text string) (Result, error) {
	spec, err := ParseSpec(text)
	if err != nil {
		return Result{}, err
	}

	row, _, err := c.pickRow(ctx, dir, spec)
	if err != nil {
		return Result{}, err
	}

	entry, err := c.CheckLog(ctx, dir, &Want{
		Spec:    spec,
		Version: row.Vers,
		SHA256:  row.SHA256,
		Size:    row.Size,
		Index:   row.Index,
	})
	if err != nil {
		return Result{}, err
	}

	tier := row.Tier
	if entry.Imported() {
		tier = TierImported
	}

	return Result{
		Package: lock.Package{
			Name:      spec.Full(),
			Version:   row.Vers,
			Publisher: entry.Publisher.String(),
			SHA256:    "sha256:" + row.SHA256,
			Index:     row.Index,
		},
		Tier:     tier,
		Note:     "",
		Imported: entry.Imported(),
	}, nil
}
