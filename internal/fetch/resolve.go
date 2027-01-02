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
	row, err := c.takeRow(ctx, spec)
	if err != nil {
		return "", err
	}

	return row.Vers, nil
}

func (c *Client) pickRow(ctx context.Context, spec Spec) (indexRow, error) {
	rows, err := c.indexRows(ctx, spec)
	if errors.Is(err, ErrNotSaved) {
		return indexRow{}, notCached(versionList, spec)
	}

	if err != nil {
		return indexRow{}, err
	}

	return pick(rows, spec)
}

// takeRow is pickRow for a version that is about to be taken, which offline must be at hand.
func (c *Client) takeRow(ctx context.Context, spec Spec) (indexRow, error) {
	if !c.Offline {
		return c.pickRow(ctx, spec)
	}

	rows, err := c.indexRows(ctx, spec)
	if errors.Is(err, ErrNotSaved) {
		return indexRow{}, notCached(versionList, spec)
	}

	if err != nil {
		return indexRow{}, err
	}

	rows, err = c.onDisk(rows, spec)
	if err != nil {
		return indexRow{}, err
	}

	return pick(rows, spec)
}

func (c *Client) indexRows(ctx context.Context, spec Spec) ([]indexRow, error) {
	body, err := c.getStatic(ctx, "/index/"+spec.Owner+"/"+spec.Name)
	if err != nil {
		return nil, named(err, spec)
	}

	c.keepNeeded("/index/"+spec.Owner+"/"+spec.Name, body)

	return c.readIndex(body, spec)
}

func (c *Client) readIndex(body []byte, spec Spec) ([]indexRow, error) {
	rows, err := parseIndex(body, spec)
	if err != nil && c.Offline {
		return nil, damaged("the saved index of "+spec.Full(), "rtly add "+spec.Full())
	}

	return rows, err
}

// Earlier is the version rtly add would take if nothing from version on were published.
func (c *Client) Earlier(ctx context.Context, spec Spec, version string) (string, error) {
	spec.Version = ""

	rows, err := c.indexRows(ctx, spec)
	if err != nil {
		return "", err
	}

	row, err := pick(slices.DeleteFunc(rows, func(row indexRow) bool {
		return !Older(row.Vers, version)
	}), spec)

	return row.Vers, err
}

// ResolveRange picks the newest version in the range that is not yanked.
func (c *Client) ResolveRange(ctx context.Context, spec Spec, rng string) (string, error) {
	spec.Version = ""

	body, err := c.getStatic(ctx, "/index/"+spec.Owner+"/"+spec.Name)
	if errors.Is(err, ErrNotSaved) {
		return "", notCached(versionList, spec)
	}

	if err != nil {
		return "", named(err, spec)
	}

	c.keepNeeded("/index/"+spec.Owner+"/"+spec.Name, body)

	rows, err := c.readIndex(body, spec)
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

	inside, err = c.onDisk(inside, spec)
	if err != nil {
		return "", err
	}

	row, err := pick(inside, spec)
	if err != nil {
		return "", err
	}

	return row.Vers, nil
}

func named(err error, spec Spec) error {
	if !errors.As(err, new(absent)) || !errors.Is(err, ErrRefused) {
		return err
	}

	if spec.Version == "" {
		return missing{err}
	}

	return missing{Fail(ErrRefused, fmt.Sprintf(
		"%s@%s not found: the package %s",
		spec.Full(), spec.Version, hub.NotFound(spec.Full()),
	))}
}

type missing struct{ error }

func (m missing) Unwrap() error { return m.error }

// NoSuchPackage reports that the hub has no package of the name asked for.
func NoSuchPackage(err error) bool { return errors.As(err, new(missing)) }
