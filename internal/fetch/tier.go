package fetch

import (
	"fmt"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/config"
)

const (
	TierImported  = "imported"
	TierSigned    = "signed"
	TierCIBuilt   = "ci-built"
	TierRechecked = "re-checked"
	TierPinned    = "pinned"
	tierLegacy    = "proved"
)

func Tiers() []string {
	return []string{TierImported, TierSigned, TierCIBuilt, TierRechecked, TierPinned}
}

func tierRank(tier string) int {
	if tier == tierLegacy {
		tier = TierSigned
	}

	return slices.Index(Tiers(), tier)
}

func checkMinTier(dir string, spec Spec, version, tier string) error {
	cfg, err := config.Load(dir)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUsage, err)
	}

	if cfg.MinTier == "" {
		return nil
	}

	floor := tierRank(cfg.MinTier)
	if floor < 0 {
		return Fail(ErrUsage, fmt.Sprintf(
			"min_tier in rtly.toml is %q: use one of %s",
			cfg.MinTier,
			strings.Join(Tiers(), ", "),
		))
	}

	if tierRank(tier) >= floor {
		return nil
	}

	return Fail(ErrRefused, fmt.Sprintf(
		"%s@%s is tier %s, below the lowest tier you accept (%s). Lower min_tier in rtly.toml to install it.",
		spec.Full(),
		version,
		tier,
		cfg.MinTier,
	))
}
