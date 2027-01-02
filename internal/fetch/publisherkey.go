package fetch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/rattlery/core/keyrules"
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

func (c *Client) checkPublisher(
	ctx context.Context, dir string, point checkpoint, entry *Entry, want *Want,
) error {
	rules, err := c.keyRules(ctx, want)
	if err != nil {
		return err
	}

	unsigned := entry.PublisherKey == "" && entry.PublisherSig == ""
	// A key that does not parse fails the signature check below.
	keyID, _ := ownerkey.KeyID(entry.PublisherKey) //nolint:errcheck // see above

	listed, owner := c.listVerdict(ctx, dir, point, entry, want, keyID)
	if !unsigned || rules.Required || len(rules.Revoked) > 0 {
		c.sayUnlisted(want.Spec.Owner, owner)
		c.noteSigns(want.Spec.Owner)
	}

	if unsigned {
		if rules.Required && want.Index >= rules.From {
			return Fail(ErrVerify, fmt.Sprintf(keyNeeded, want.Spec.Full()))
		}
	} else {
		err = c.checkSigned(rules, &listed, entry, want)
		if err != nil {
			return err
		}
	}

	return c.refuseListed(&listed, owner, entry, want, keyID)
}

// checkSigned holds a signed entry to its signature and to what the page has revoked.
func (c *Client) checkSigned(
	rules *keyRules, listed *keyrules.Verdict, entry *Entry, want *Want,
) error {
	err := c.checkSignature(entry, want)
	if err != nil {
		return err
	}

	// A replaced key says so, also when the page lists it as revoked.
	if listed.Removed != nil && listed.Removed.Due != 0 {
		return nil
	}

	return rules.refuseRevoked(entry, want)
}

func (c *Client) checkSignature(entry *Entry, want *Want) error {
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

	return nil
}

func (rules *keyRules) refuseRevoked(entry *Entry, want *Want) error {
	keyID, err := ownerkey.KeyID(entry.PublisherKey)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrVerify, err)
	}

	for _, gone := range rules.Revoked {
		if gone.KeyID == keyID && want.Index >= gone.From {
			return Fail(ErrVerify, fmt.Sprintf(keyRevoked, want.Spec.Full(), gone.From))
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
		// Saved only where nothing is, so that a page gone missing erases no rules.
		if _, _, found := c.copyOf(c.hub(path)); !found {
			c.keepNeeded(path, []byte("{}"))
		}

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
