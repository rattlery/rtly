package fetch

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/rattlery/rtly/internal/constraint"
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

// ResolveRange picks the newest version in the range that is not yanked.
func (c *Client) ResolveRange(ctx context.Context, spec Spec, rng string) (string, error) {
	spec.Version = ""

	body, err := c.getStatic(ctx, "/index/"+spec.Owner+"/"+spec.Name)
	if err != nil {
		return "", named(err, spec)
	}

	rows, err := parseIndex(body, spec)
	if err != nil {
		return "", err
	}

	inside := slices.DeleteFunc(slices.Clone(rows), func(row indexRow) bool {
		return !constraint.Match(rng, row.Vers)
	})
	if len(inside) == 0 {
		return "", Fail(ErrRefused, fmt.Sprintf(
			"no version of %s is in the range %s%s", spec.Full(), rng, publishedList(rows),
		))
	}

	row, err := pick(inside, spec)
	if err != nil {
		return "", err
	}

	return row.Vers, nil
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
