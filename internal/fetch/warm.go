package fetch

import (
	"context"

	"github.com/rattlery/rtly/internal/lock"
	"golang.org/x/sync/errgroup"
)

const (
	warmReads   = 8
	claimReads  = 4
	warmArchive = 8 << 20
)

// unseenDownload holds the size an archive read ahead may have, which the log has not confirmed yet.
type unseenDownload struct{}

// Warm reads in parallel what the checks that follow read one after another from the run's memory.
// It decides nothing: every check still reads and verifies what it uses.
func (c *Client) Warm(ctx context.Context, dir string, specs []Spec) {
	c.warmRows(ctx, dir, specs, func(*indexRow) {})
}

// WarmArchives is Warm with the archives fetched into the cache beside it.
func (c *Client) WarmArchives(ctx context.Context, dir string, specs []Spec) {
	c.warmRows(ctx, dir, specs, func(row *indexRow) {
		if c.CacheDir != "" && row.Size > 0 && row.Size <= warmArchive {
			quiet := context.WithValue(ctx, unseenDownload{}, row.Size)
			//nolint:errcheck // the check reads it again
			_, _ = c.download(quiet, row.SHA256, row.Size)
		}
	})
}

// WarmClaims reads in parallel the pages that Claims then reads one package after another.
func (c *Client) WarmClaims(ctx context.Context, specs []Spec) {
	if !c.Reuse || c.Offline {
		return
	}

	var group errgroup.Group

	group.SetLimit(claimReads)

	for _, spec := range specs {
		group.Go(func() error {
			c.warmVersion(ctx, spec)

			return nil
		})
	}

	_ = group.Wait() //nolint:errcheck // no read returns an error
}

func (c *Client) warmVersion(ctx context.Context, spec Spec) {
	path := "/v0/packages/" + spec.Owner + "/" + spec.Name + "/" + spec.Version
	//nolint:errcheck // the read that needs it meets the same error
	_, _ = c.get(ctx, c.hub(path), maxClaims)
}

// WarmSpec is Warm for one package as it was typed.
func (c *Client) WarmSpec(ctx context.Context, dir, text string) {
	spec, err := ParseSpec(text)
	if err == nil {
		c.Warm(ctx, dir, []Spec{spec})
	}
}

func (c *Client) warmRows(ctx context.Context, dir string, specs []Spec, each func(*indexRow)) {
	if !c.Reuse || c.Offline {
		return
	}

	rows := make([]*indexRow, len(specs))

	var first errgroup.Group

	first.SetLimit(warmReads)
	first.Go(func() error {
		_, err := c.trust(ctx)

		return err
	})
	first.Go(func() error {
		_, err := c.getStatic(ctx, "/log/checkpoint")

		return err
	})

	first.Go(func() error {
		c.WarmKeys(ctx, specs)

		return nil
	})

	for i, spec := range specs {
		first.Go(func() error {
			row, err := c.pickRow(ctx, spec)
			if err == nil {
				rows[i] = &row
			}

			return err
		})
	}

	_ = first.Wait() //nolint:errcheck // the checks that follow meet the same errors

	point := c.warmCheckpoint(ctx, dir)

	var then errgroup.Group

	then.SetLimit(warmReads)
	c.warmKeyEntries(ctx, &then, specs, point)

	for i, spec := range specs {
		row := rows[i]
		if row == nil {
			continue
		}

		c.warmRow(ctx, &then, spec, row, point)

		then.Go(func() error {
			each(row)

			return nil
		})
	}

	_ = then.Wait() //nolint:errcheck // the checks that follow meet the same errors
}

func (c *Client) warmRow(
	ctx context.Context,
	group *errgroup.Group,
	spec Spec,
	row *indexRow,
	point checkpoint,
) {
	group.Go(func() error {
		_, err := c.getStatic(ctx, "/v0/packages/"+spec.Owner+"/"+spec.Name)

		return err
	})

	for _, index := range []int64{row.Index, row.Moved} {
		if index > 0 && index < point.Size {
			group.Go(func() error {
				_, err := c.logLine(ctx, index, point)

				return err
			})
		}
	}
}

// warmCheckpoint returns one of size zero when there is none to use.
func (c *Client) warmCheckpoint(ctx context.Context, dir string) checkpoint {
	var none checkpoint

	policy, err := LoadPolicy(dir)
	if err != nil {
		return none
	}

	point, err := c.checkpoint(ctx, dir, policy)
	if err != nil {
		return none
	}

	return point
}

// WarmNotes reads in parallel the pages that yank, dispute and advisory notes come from.
func (c *Client) WarmNotes(ctx context.Context, pkgs []lock.Package) {
	if !c.Reuse {
		return
	}

	var group errgroup.Group

	group.SetLimit(warmReads)

	for _, pkg := range pkgs {
		owner, name := lock.SplitName(pkg.Name)

		for _, path := range []string{"/index/", "/v0/packages/"} {
			group.Go(func() error {
				_, err := c.getStatic(ctx, path+owner+"/"+name)

				return err
			})
		}
	}

	_ = group.Wait() //nolint:errcheck // the ordered loop meets the same errors
}

// LockSpecs names each locked package at its locked version.
func LockSpecs(pkgs []lock.Package) []Spec {
	specs := make([]Spec, 0, len(pkgs))

	for _, pkg := range pkgs {
		spec, err := ParseSpec(pkg.Name + "@" + pkg.Version)
		if err == nil {
			specs = append(specs, spec)
		}
	}

	return specs
}
