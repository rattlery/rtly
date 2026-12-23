package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/say"
)

type effect int

const (
	cannotTell effect = iota
	tookEffect
	noEffect
)

type revokedKey struct {
	KeyID string `json:"key_id"` //nolint:tagliatelle // the hub fixes this name
}

type ownerKeys struct {
	Revoked  []revokedKey `json:"revoked_keys"` //nolint:tagliatelle // the hub fixes this name
	Required bool         `json:"key_required"` //nolint:tagliatelle // the hub fixes this name
}

type publisherPackage struct {
	Owner string `json:"owner"`
	Name  string `json:"name"`
}

func (k *ownerKeys) removed(keyID string) effect {
	for _, gone := range k.Revoked {
		if gone.KeyID == keyID {
			return tookEffect
		}
	}

	return noEffect
}

// lookUpKeys reads the owner's key rules from its first package, the only public place they show.
func lookUpKeys(ctx context.Context, deps env, owner string) (ownerKeys, bool) {
	var keys ownerKeys

	var page struct {
		Packages []publisherPackage `json:"packages"`
	}

	client, err := newFetch(deps)
	if err != nil {
		return keys, false
	}

	client.Notes = nil

	body, err := client.Publisher(ctx, owner)
	if err != nil || json.Unmarshal(body, &page) != nil || len(page.Packages) == 0 {
		return keys, false
	}

	body, err = client.Package(ctx, page.Packages[0].Owner+"/"+page.Packages[0].Name)
	if err != nil || json.Unmarshal(body, &keys) != nil {
		return keys, false
	}

	return keys, true
}

// lostKeyChange asks the hub what a key change with a lost answer did.
func lostKeyChange(deps env, verb string, err error, check func() effect) error {
	var network *hub.NetworkError
	if check == nil || !errors.As(err, &network) || !network.MayHaveArrived {
		return err
	}

	switch check() {
	case tookEffect:
		say.Printf(deps.stdout, "%s\nThe answer was lost, but the hub shows the change.\n", verb)

		return nil
	case noEffect:
		network.MayHaveArrived = false
		network.Msg = strings.TrimSuffix(network.Msg, "the change may have been made") +
			"the hub does not show the change, so it did not take effect"
	case cannotTell:
		return err
	default:
	}

	return err
}

// lostLink names where the linked groups show, as the hub gives rtly no way to read them.
func lostLink(ctx context.Context, deps env, err error) error {
	var network *hub.NetworkError
	if !errors.As(err, &network) || !network.MayHaveArrived {
		return err
	}

	page := "your account page on the hub"

	site, siteErr := deps.client.Site(ctx)
	if siteErr == nil && site != "" {
		page = site + "/account"
	}

	network.Msg = network.Msg + ". See the linked groups on " + page

	return err
}
