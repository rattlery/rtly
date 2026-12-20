package fetch

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/rattlery/rtly/internal/config"
)

const hoursOver = time.Hour

type Pick struct {
	Version string
	Note    string
}

func CooldownFor(dir string, override int) (time.Duration, error) {
	if override >= 0 {
		return time.Duration(override) * hoursOver, nil
	}

	cfg, err := config.Load(dir)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", ErrUsage, err)
	}

	return time.Duration(cfg.CooldownHours) * hoursOver, nil
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}

	return time.Now()
}

func (c *Client) published(
	ctx context.Context,
	dir string,
	spec Spec,
	row *indexRow,
) (time.Time, error) {
	entry, err := c.CheckLog(ctx, dir, &Want{
		Spec: spec, Version: row.Vers, SHA256: row.SHA256, Size: -1, Index: row.Index,
	})
	if err != nil {
		return time.Time{}, err
	}

	stamp, err := time.Parse(time.RFC3339, entry.Time)
	if err != nil {
		return time.Time{}, fmt.Errorf(
			"%w: the log entry for %s@%s has no readable publish time",
			ErrVerify, spec.Full(), row.Vers,
		)
	}

	return stamp, nil
}

func ago(age time.Duration) string {
	if age < hoursOver {
		return fmt.Sprintf("%d minutes", max(int(age/time.Minute), 1))
	}

	return fmt.Sprintf("%d hours", int(age/hoursOver))
}

func (c *Client) Resolve(ctx context.Context, dir string, spec Spec) (Pick, error) {
	row, note, err := c.pickRow(ctx, dir, spec)
	if err != nil {
		return Pick{}, err
	}

	return Pick{Version: row.Vers, Note: note}, nil
}

func (c *Client) pickRow(ctx context.Context, dir string, spec Spec) (indexRow, string, error) {
	body, err := c.get(ctx, c.hub("/index/"+spec.Owner+"/"+spec.Name), maxSmall)
	if err != nil {
		return indexRow{}, "", err
	}

	rows, err := parseIndex(body, spec)
	if err != nil {
		return indexRow{}, "", err
	}

	if spec.Version != "" || c.Cooldown <= 0 {
		row, pickErr := pick(rows, spec)

		return row, "", pickErr
	}

	return c.eligible(ctx, dir, spec, rows)
}

func (c *Client) eligible(
	ctx context.Context, dir string, spec Spec, rows []indexRow,
) (indexRow, string, error) {
	open := slices.DeleteFunc(slices.Clone(rows), func(row indexRow) bool { return row.Yanked })
	slices.SortFunc(open, func(left, right indexRow) int {
		switch {
		case newer(left.Vers, right.Vers):
			return -1
		case newer(right.Vers, left.Vers):
			return 1
		default:
			return 0
		}
	})

	if len(open) == 0 {
		return indexRow{}, "", fmt.Errorf(
			"%w: no installable version of %s",
			ErrRefused,
			spec.Full(),
		)
	}

	var held *indexRow

	var heldAge time.Duration

	for idx := range open {
		stamp, err := c.published(ctx, dir, spec, &open[idx])
		if err != nil {
			return indexRow{}, "", err
		}

		age := c.now().Sub(stamp)
		if age >= c.Cooldown {
			return open[idx], c.holdNote(spec, held, heldAge, open[idx].Vers), nil
		}

		if held == nil {
			held, heldAge = &open[idx], age
		}
	}

	return indexRow{}, "", Fail(ErrRefused, c.holdNote(spec, held, heldAge, "")+
		fmt.Sprintf(
			" No older version is installable: wait, or run rtly add %s@%s.",
			spec.Full(),
			held.Vers,
		))
}

func (c *Client) holdNote(spec Spec, held *indexRow, age time.Duration, use string) string {
	if held == nil {
		return ""
	}

	text := fmt.Sprintf(
		"%s %s was published %s ago and is held back by the %d hour cooldown.",
		spec.Full(), held.Vers, ago(age), int(c.Cooldown/hoursOver),
	)

	if use == "" {
		return text
	}

	return fmt.Sprintf(
		"%s Using %s. To take it now: rtly add %s@%s",
		text,
		use,
		spec.Full(),
		held.Vers,
	)
}
