package fetch

import "context"

// LeaveProject makes a run check against the project's saved log state and write none of it.
func LeaveProject(ctx context.Context) context.Context {
	return context.WithValue(ctx, leaveProject{}, true)
}

func (c *Client) Info(ctx context.Context, dir, text string) (Result, error) {
	spec, err := ParseSpec(text)
	if err != nil {
		return Result{}, err
	}

	ctx = LeaveProject(ctx)

	row, err := c.pickRow(ctx, spec)
	if err != nil {
		return Result{}, err
	}

	entry, err := c.CheckLog(ctx, dir, &Want{
		Spec:    row.of(spec),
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
		Name:      spec.Full(),
		Signed:    row.Signed,
		Module:    row.Module,
		Version:   row.Vers,
		Publisher: entry.Publisher.String(),
		SHA256:    "sha256:" + row.SHA256,
		Index:     row.Index,
		Direct:    false,
		Tier:      tier,
		Imported:  entry.Imported(),
		TrustTier: trustTier(&entry),
	}, nil
}
