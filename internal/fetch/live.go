package fetch

import (
	"context"
	"fmt"
)

func (c *Client) LiveSHA256(ctx context.Context, spec Spec) (string, error) {
	body, err := c.get(ctx, c.hub("/index/"+spec.Owner+"/"+spec.Name), maxSmall)
	if err != nil {
		return "", err
	}

	rows, err := parseIndex(body, spec)
	if err != nil {
		return "", err
	}

	for i := range rows {
		if rows[i].Vers == spec.Version {
			return rows[i].SHA256, nil
		}
	}

	return "", Fail(
		ErrRefused,
		fmt.Sprintf("%s@%s is not in the hub's index", spec.Full(), spec.Version),
	)
}
