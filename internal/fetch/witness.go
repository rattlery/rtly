package fetch

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/rattlery/core/witness"
	"github.com/rattlery/rtly/internal/config"
)

const (
	envWitnessKeys   = "RTLY_WITNESS_KEYS"
	envWitnessQuorum = "RTLY_WITNESS_QUORUM"
)

// A mistake in rtly.toml is not a failed check.
func policyProblem(err error) error {
	if errors.Is(err, ErrUsage) {
		return err
	}

	return fmt.Errorf("%w: %w", ErrVerify, err)
}

func LoadPolicy(dir string) (witness.Policy, error) {
	var none witness.Policy

	vkeys := strings.FieldsFunc(os.Getenv(envWitnessKeys), func(r rune) bool {
		return r == ',' || r == ' ' || r == '\n' || r == ';'
	})

	quorum := 0

	if text := os.Getenv(envWitnessQuorum); text != "" {
		parsed, err := strconv.Atoi(text)
		if err != nil {
			return none, fmt.Errorf("%w: %s", witness.ErrQuorum, envWitnessQuorum)
		}

		quorum = parsed
	}

	if dir != "" {
		cfg, err := config.Load(dir)
		if err != nil {
			return none, Fail(ErrUsage, err.Error())
		}

		vkeys = append(vkeys, cfg.WitnessKeys...)

		if cfg.WitnessQuorum != 0 {
			quorum = cfg.WitnessQuorum
		}
	}

	return witness.NewPolicy(vkeys, quorum) //nolint:wrapcheck // core's error is the message
}
