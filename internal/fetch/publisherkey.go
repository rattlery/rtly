package fetch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/rattlery/rtly/internal/ownerkey"
)

func (c *Client) checkPublisher(ctx context.Context, entry *Entry, want *Want) error {
	required, err := c.keyRequired(ctx, want)
	if err != nil {
		return err
	}

	if entry.PublisherKey == "" && entry.PublisherSig == "" {
		if required {
			return Fail(
				ErrVerify,
				want.Spec.Full()+" needs a publisher key signature and the log entry has none",
			)
		}

		return nil
	}

	err = ownerkey.Verify(
		entry.PublisherKey,
		entry.PublisherSig,
		entry.Name,
		entry.Version,
		normHex(entry.SHA256),
	)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrVerify, err)
	}

	return nil
}

func (c *Client) keyRequired(ctx context.Context, want *Want) (bool, error) {
	body, err := c.get(ctx, c.hub("/v0/packages/"+want.Spec.Owner+"/"+want.Spec.Name), maxSmall)
	if errors.Is(err, ErrRefused) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	var rule struct {
		From     int64 `json:"key_required_from"` //nolint:tagliatelle // the hub fixes this name
		Required bool  `json:"key_required"`      //nolint:tagliatelle // the hub fixes this name
	}

	err = json.Unmarshal(body, &rule)
	if err != nil {
		return false, fmt.Errorf("%w: package %s: %w", ErrVerify, want.Spec.Full(), err)
	}

	return rule.Required && want.Index >= rule.From, nil
}
