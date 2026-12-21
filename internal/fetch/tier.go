package fetch

import (
	"fmt"
	"strings"

	"github.com/rattlery/core/tier"
	"github.com/rattlery/rtly/internal/config"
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

func checkMinTier(dir string, spec Spec, version, name string) error {
	cfg, err := config.Load(dir)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUsage, err)
	}

	if cfg.MinTier == "" {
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

	if have, ok := parseTier(name); ok && have.Meets(floor) {
		return nil
	}

	return Fail(ErrRefused, fmt.Sprintf(
		"%s@%s is tier %s, below the lowest tier you accept (%s). Lower min_tier in rtly.toml to install it.",
		spec.Full(),
		version,
		name,
		cfg.MinTier,
	))
}
