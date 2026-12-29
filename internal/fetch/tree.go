package fetch

import (
	"context"
	"fmt"
	"slices"

	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
)

func (c *Client) AddTree(ctx context.Context, dir, text string, direct bool) ([]Result, error) {
	c.WarmSpec(ctx, dir, text)

	file, err := lock.Read(dir)
	if err != nil {
		return nil, fmt.Errorf("lock: %w", err)
	}

	root, err := c.install(ctx, dir, text)
	if err != nil {
		return nil, err
	}

	root.Direct = direct

	walk, err := c.newTree(dir, file, &root)
	if err != nil {
		return nil, err
	}

	err = walk.run(ctx)
	if err != nil {
		return nil, err
	}

	results := walk.results()

	for i := range results {
		c.sayMoved(ctx, dir, file, &results[i].Package)
		file = file.With(&results[i].Package)
	}

	err = c.writeLock(dir, results, file)
	if err != nil {
		return nil, err
	}

	dropped, err := graph.Prune(dir)
	if err != nil {
		return nil, fmt.Errorf("lock: %w", err)
	}

	results = slices.DeleteFunc(results, func(res Result) bool {
		return res.Name != root.Name && slices.Contains(dropped, res.Name)
	})

	for i := range results {
		walk.warn(&results[i].Package)
	}

	return results, nil
}

func (c *Client) writeLock(dir string, all []Result, file lock.File) error {
	if c.BeforeLock != nil {
		err := c.BeforeLock(all)
		if err != nil {
			return err
		}
	}

	err := lock.Write(dir, file)
	if err != nil {
		return fmt.Errorf("lock: %w", err)
	}

	return nil
}

// sayMoved warns when the archive of a locked version is no longer the one rtly.lock named.
func (c *Client) sayMoved(ctx context.Context, dir string, file lock.File, next *lock.Package) {
	old, found := file.Find(next.Name)
	if found && old.Version == next.Version && old.SHA256 != next.SHA256 {
		if _, off := c.OffLog(ctx, dir, &old); off {
			c.notef(
				"Warning: %s@%s is not the archive rtly.lock named, since that row did not "+
					"match the signed log: it was %s and is now %s.",
				next.Name, next.Version, old.SHA256, next.SHA256,
			)

			return
		}

		c.notef(
			"Warning: %s@%s is not the archive rtly.lock named: it was %s and is now %s.",
			next.Name, next.Version, old.SHA256, next.SHA256,
		)
	}
}

func MissingDeps(dir string, file lock.File, row *lock.Package) bool {
	deps, ok := graph.ManifestDeps(dir, row)
	if !ok {
		return false
	}

	for _, dep := range deps {
		if _, found := file.Find(dep.Name); !found {
			return true
		}
	}

	return false
}
