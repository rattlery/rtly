package fetch

import (
	"context"
	"fmt"

	"golang.org/x/mod/semver"
)

func (c *Client) LiveSHA256(ctx context.Context, spec Spec) (string, error) {
	body, err := c.getStatic(ctx, "/index/"+spec.Owner+"/"+spec.Name)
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

// Release is what the index says of one version: its digest, empty when it is not
// published, and the highest version that is not yanked.
type Release struct {
	SHA256, Newest string
}

// Released looks spec's version up in the index.
func (c *Client) Released(ctx context.Context, spec Spec) (Release, error) {
	var out Release

	body, err := c.getStatic(ctx, "/index/"+spec.Owner+"/"+spec.Name)
	if err != nil {
		return out, err
	}

	rows, err := parseIndex(body, spec)
	if err != nil {
		return out, err
	}

	for index := range rows {
		row := &rows[index]
		if row.Vers == spec.Version {
			out.SHA256 = row.SHA256
		}

		if !row.Yanked && (out.Newest == "" || semver.Compare("v"+row.Vers, "v"+out.Newest) > 0) {
			out.Newest = row.Vers
		}
	}

	return out, nil
}
