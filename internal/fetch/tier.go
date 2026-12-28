package fetch

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/rattlery/core/tier"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	TierImported  = string(tier.Imported)
	TierSigned    = string(tier.Signed)
	TierCIBuilt   = string(tier.CIBuilt)
	TierRechecked = string(tier.Rechecked)
	TierPinned    = string(tier.Pinned)
	tierLegacy    = "proved"
)

func Tiers() []string {
	return []string{TierImported, TierSigned, TierCIBuilt, TierRechecked, TierPinned}
}

func parseTier(name string) (tier.Name, bool) {
	if name == tierLegacy {
		name = TierSigned
	}

	return tier.Parse(name)
}

func loggedKind(entry *Entry) tier.Kind {
	switch {
	case entry.Imported():
		return tier.KindImport
	case entry.Publisher.CI != "":
		return tier.KindCI
	case entry.Publisher.GitHub != "":
		return tier.KindLogin
	default:
		return ""
	}
}

func (c *Client) verifiedTier(
	ctx context.Context, dir string, entry *Entry, want *Want, floor tier.Name,
) (tier.Name, error) {
	file, err := lock.Read(dir)
	if err != nil {
		return "", fmt.Errorf("lock: %w", err)
	}

	if pin, ok := file.Find(want.Spec.Full()); ok && normHex(pin.SHA256) == want.SHA256 {
		return tier.Pinned, nil
	}

	facts := tier.Facts{Kind: loggedKind(entry), Rechecked: false, Disputed: false}

	if floor == tier.Rechecked {
		facts.Rechecked, err = c.rechecked(ctx, dir, want)
		if errors.Is(err, ErrNetwork) {
			return "", fmt.Errorf(
				"could not check whether %s@%s is re-checked, try again: %w",
				want.Spec.Full(), want.Version, err,
			)
		}

		if err != nil {
			return "", err
		}
	}

	name, err := tier.Of(facts)
	if err != nil {
		return "unknown", nil //nolint:nilerr // no logged publisher meets no floor
	}

	return name, nil
}

const partlyProved = "some properties are not proved"

// MinTierRefusal says why min_tier refuses a version that shows as re-checked, or nothing.
func MinTierRefusal(dir, name, sha256 string, proved, total int) string {
	cfg, err := config.Load(dir)
	if err != nil || proved >= total {
		return ""
	}

	floor, known := parseTier(cfg.MinTier)
	if !known || floor != tier.Rechecked {
		return ""
	}

	file, err := lock.Read(dir)
	if err == nil {
		pin, found := file.Find(name)
		if found && normHex(pin.SHA256) == normHex(sha256) {
			return ""
		}
	}

	return "min_tier " + cfg.MinTier + " refuses it: " + partlyProved
}

// MinTierWarns says that min_tier takes a Partial version whose listed claims all passed, or nothing.
func MinTierWarns(dir string) string {
	cfg, err := config.Load(dir)
	if err != nil {
		return ""
	}

	floor, known := parseTier(cfg.MinTier)
	if !known || floor != tier.Rechecked {
		return ""
	}

	return "min_tier " + cfg.MinTier + " takes it with a warning: rattlery.dev shows it as Partial"
}

// UnknownMinTier warns of a min_tier that rtly does not know, or says nothing.
func UnknownMinTier(dir string) string {
	cfg, err := config.Load(dir)
	if err != nil || cfg.MinTier == "" {
		return ""
	}

	if _, known := parseTier(cfg.MinTier); known {
		return ""
	}

	return fmt.Sprintf("min_tier in rtly.toml is %q, a tier rtly does not know: use one of %s",
		cfg.MinTier, strings.Join(Tiers(), ", "))
}

func (c *Client) checkMinTier(ctx context.Context, dir string, entry *Entry, want *Want) error {
	cfg, err := config.Load(dir)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUsage, err)
	}

	if cfg.MinTier == "" {
		return nil
	}

	if c.AnyTier {
		level := trustTier(entry)
		if c.ShownLevel != nil {
			level = c.ShownLevel(ctx, want.Spec.Full(), want.Version, level)
		}

		c.warnf("min_tier covers dependencies, not the toolchain, whose own level is %s", level)

		return nil
	}

	floor, known := parseTier(cfg.MinTier)
	if !known {
		return Fail(ErrUsage, fmt.Sprintf(
			"min_tier in rtly.toml is %q: use one of %s",
			cfg.MinTier,
			strings.Join(Tiers(), ", "),
		))
	}

	have, err := c.verifiedTier(ctx, dir, entry, want, floor)
	if err != nil {
		return err
	}

	if have.Meets(floor) {
		return nil
	}

	return Fail(ErrRefused, fmt.Sprintf(
		"%s@%s is tier %s, below the lowest tier you accept (%s). Lower min_tier in rtly.toml to install it.",
		want.Spec.Full(),
		want.Version,
		have,
		cfg.MinTier,
	))
}
