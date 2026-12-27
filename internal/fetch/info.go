package fetch

import "context"

func (c *Client) Info(ctx context.Context, dir, text string) (Result, error) {
	spec, err := ParseSpec(text)
	if err != nil {
		return Result{}, err
	}

	ctx = context.WithValue(ctx, leaveProject{}, true)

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
		Names:     row.Names,
		RepoRules: row.RepoRules,
	}, nil
}
