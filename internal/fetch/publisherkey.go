package fetch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/rattlery/rtly/internal/ownerkey"
	"github.com/rattlery/rtly/internal/say"
)

type revokedKey struct {
	KeyID string `json:"key_id"` //nolint:tagliatelle // the hub fixes this name
	From  int64  `json:"from"`
}

type keyRules struct {
	Revoked  []revokedKey `json:"revoked_keys"`      //nolint:tagliatelle // the hub fixes this name
	From     int64        `json:"key_required_from"` //nolint:tagliatelle // the hub fixes this name
	Required bool         `json:"key_required"`      //nolint:tagliatelle // the hub fixes this name
}

func (c *Client) checkPublisher(ctx context.Context, entry *Entry, want *Want) error {
	rules, err := c.keyRules(ctx, want)
	if err != nil {
		return err
	}

	if entry.PublisherKey == "" && entry.PublisherSig == "" {
		if rules.Required && want.Index >= rules.From {
			return Fail(
				ErrVerify,
				want.Spec.Full()+" needs a publisher key signature and the log entry has none: "+
					"ask the publisher to publish a signed version",
			)
		}

		return nil
	}

	form, err := ownerkey.Verify(
		entry.PublisherKey,
		entry.PublisherSig,
		entry.Name,
		entry.Version,
		normHex(entry.SHA256),
		normHex(entry.ClaimsSHA256),
	)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrVerify, err)
	}

	if form == ownerkey.FormLegacy && c.Notes != nil {
		release := want.Spec.Full() + "@" + want.Version
		if _, said := c.memo.noted.LoadOrStore(release, true); !said {
			say.Printf(c.Notes, "Note: %s has an owner signature that does not cover its claims.\n",
				release)
		}
	}

	return rules.refuseRevoked(entry, want)
}

func (rules *keyRules) refuseRevoked(entry *Entry, want *Want) error {
	keyID, err := ownerkey.KeyID(entry.PublisherKey)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrVerify, err)
	}

	for _, gone := range rules.Revoked {
		if gone.KeyID == keyID && want.Index >= gone.From {
			return Fail(
				ErrVerify,
				want.Spec.Full()+" is signed by a key revoked at log entry "+
					strconv.FormatInt(gone.From, 10),
			)
		}
	}

	return nil
}

func (c *Client) keyRules(ctx context.Context, want *Want) (*keyRules, error) {
	path := "/v0/packages/" + want.Spec.Owner + "/" + want.Spec.Name

	body, err := c.getStatic(ctx, path)
	if errors.As(err, new(barred)) {
		// Nothing is saved, so the rules an earlier run saved still hold offline.
		c.warnf("not checked: whether %s requires a publisher key or has revoked one, "+
			"since its page was refused", want.Spec.Full())

		return &keyRules{Revoked: nil, From: 0, Required: false}, nil
	}

	if errors.Is(err, ErrRefused) {
		c.keepNeeded(path, []byte("{}"))

		return &keyRules{Revoked: nil, From: 0, Required: false}, nil
	}

	if c.Offline && errors.Is(err, ErrNotSaved) {
		c.NotCheckedf(
			"publisher key rules",
			"whether %s requires a publisher key or has revoked one",
			want.Spec.Full(),
		)

		return &keyRules{Revoked: nil, From: 0, Required: false}, nil
	}

	if err != nil {
		return nil, err
	}

	c.keepNeeded(path, body)

	var rules keyRules

	err = json.Unmarshal(body, &rules)
	if err != nil && c.Offline {
		return nil, damaged("the saved page of "+want.Spec.Full(), "rtly verify")
	}

	if err != nil {
		return nil, fmt.Errorf("%w: package %s: %w", ErrVerify, want.Spec.Full(), err)
	}

	return &rules, nil
}
