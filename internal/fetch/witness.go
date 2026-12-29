package fetch

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/core/witness"
	"github.com/rattlery/rtly/internal/config"
)

const (
	envWitnessKeys   = "RTLY_WITNESS_KEYS"
	envWitnessQuorum = "RTLY_WITNESS_QUORUM"
	vkeyParts        = 3
)

// A mistake in rtly.toml is not a failed check.
func policyProblem(err error) error {
	if errors.Is(err, ErrUsage) {
		return err
	}

	return fmt.Errorf("%w: %w", ErrVerify, err)
}

// Policy is what the user and the project each require of a checkpoint. Neither lowers the other.
type Policy struct {
	keys    []string
	project witness.Policy
	number  int
}

func LoadPolicy(dir string) (Policy, error) {
	out, err := userPolicy()
	if err != nil || dir == "" {
		return out, err
	}

	cfg, err := config.Load(dir)
	if err != nil {
		return Policy{}, Fail(ErrUsage, err.Error())
	}

	out.project, err = projectPolicy(&cfg, out.keys)

	return out, err
}

func userPolicy() (Policy, error) {
	none := Policy{keys: nil, project: witness.Policy{}, number: 0}
	out := none

	out.keys = strings.FieldsFunc(os.Getenv(envWitnessKeys), func(r rune) bool {
		return r == ',' || r == ' ' || r == '\n' || r == ';'
	})

	_, err := witness.NewPolicy(out.keys, 0)
	if err != nil {
		return none, err //nolint:wrapcheck // core's error is the message
	}

	if text := os.Getenv(envWitnessQuorum); text != "" {
		out.number, err = strconv.Atoi(text)
		if err != nil || out.number < 0 {
			return none, fmt.Errorf("%w: %s", witness.ErrQuorum, envWitnessQuorum)
		}
	}

	return out, nil
}

func projectPolicy(cfg *config.Config, userKeys []string) (witness.Policy, error) {
	asked := cfg.WitnessQuorum
	if asked == 0 {
		asked = len(once(cfg.WitnessKeys))
	}

	if asked == 0 {
		return witness.Policy{}, nil
	}

	//nolint:wrapcheck // core's error is the message
	return witness.NewPolicy(once(slices.Concat(userKeys, cfg.WitnessKeys)), asked)
}

func (p Policy) active() bool { return p.number > 0 || len(p.keys) > 0 || p.project.Active() }

// own is the user's requirement, over the user's witnesses and, for a number, rtly's listed ones.
func (p Policy) own(listed []string) (witness.Policy, error) {
	pool := once(p.keys)

	if p.number > 0 {
		pool = once(slices.Concat(listed, p.keys))
	}

	if p.number > len(pool) {
		return witness.Policy{}, ownUnmetError{number: p.number, trusted: len(pool)}
	}

	return witness.NewPolicy(pool, p.number) //nolint:wrapcheck // core's error is the message
}

// once keeps one key per witness, the post-quantum form where both are listed.
func once(vkeys []string) []string {
	var out []string

	seen := map[string]int{}

	for _, vkey := range vkeys {
		vkey = strings.TrimSpace(vkey)
		classical, _, hybrid := strings.Cut(vkey, "|")
		parts := strings.SplitN(classical, "+", vkeyParts)
		public := parts[len(parts)-1]
		index, found := seen[public]

		switch {
		case vkey == "":
		case !found:
			seen[public] = len(out)
			out = append(out, vkey)
		case hybrid:
			out[index] = vkey
		default:
		}
	}

	return out
}

type ownUnmetError struct{ number, trusted int }

func (e ownUnmetError) Error() string {
	said := fmt.Sprintf("%v: your own %s is %d", ErrVerify, envWitnessQuorum, e.number)

	if e.number > e.trusted {
		return said + fmt.Sprintf(" but you and rtly together trust only %d (a project's keys do "+
			"not count), so add a witness of yours with --witness-key or lower your number", e.trusted)
	}

	return said + " and not that many witnesses you or rtly trust have signed this checkpoint " +
		"(a project's keys do not count), so try again shortly or lower your number"
}

func (ownUnmetError) Unwrap() []error { return []error{ErrVerify, witness.ErrUnmet} }
