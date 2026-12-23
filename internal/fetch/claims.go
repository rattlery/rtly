package fetch

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/rattlery/rtly/internal/diff"
)

const MaxClaims = maxClaims

func (c *Client) Claims(ctx context.Context, spec Spec) (diff.Claims, error) {
	body, err := c.get(
		ctx, c.hub("/v0/packages/"+spec.Owner+"/"+spec.Name+"/"+spec.Version), maxClaims,
	)
	if err != nil {
		c.notLookedUp(err)

		return diff.Claims{}, err
	}

	var reply struct {
		Claims diff.Claims `json:"claims"`
	}

	err = json.Unmarshal(body, &reply)
	if err != nil {
		return diff.Claims{}, fmt.Errorf(
			"%w: claims of %s@%s: %w", ErrVerify, spec.Full(), spec.Version, err,
		)
	}

	return reply.Claims, nil
}

func IsNewer(left, right string) bool { return newer(left, right) }
