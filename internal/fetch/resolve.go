package fetch

import (
	"context"
	"errors"
	"fmt"

	"github.com/rattlery/rtly/internal/hub"
)

func (c *Client) Resolve(ctx context.Context, spec Spec) (string, error) {
	row, err := c.pickRow(ctx, spec)
	if err != nil {
		return "", err
	}

	return row.Vers, nil
}

func (c *Client) pickRow(ctx context.Context, spec Spec) (indexRow, error) {
	body, err := c.getStatic(ctx, "/index/"+spec.Owner+"/"+spec.Name)
	if err != nil {
		return indexRow{}, named(err, spec)
	}

	rows, err := parseIndex(body, spec)
	if err != nil {
		return indexRow{}, err
	}

	return pick(rows, spec)
}

func named(err error, spec Spec) error {
	if spec.Version == "" || !errors.As(err, new(absent)) || !errors.Is(err, ErrRefused) {
		return err
	}

	return Fail(ErrRefused, fmt.Sprintf(
		"%s@%s not found: the package %s",
		spec.Full(), spec.Version, hub.NotFound(spec.Full()),
	))
}
