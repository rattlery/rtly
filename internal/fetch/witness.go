package fetch

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/core/logcheck"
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

type Policy struct {
	keys          []string
	projectPool   []string
	project       witness.Policy
	number        int
	asked, listed int
	// chosen is set when rtly.toml gives a number, not only keys.
	chosen bool
}

func LoadPolicy(dir string) (*Policy, error) {
	out, err := userPolicy()
	if err != nil || dir == "" {
		return out, err
	}

	cfg, err := config.Load(dir)
	if err != nil {
		return nil, Fail(ErrUsage, err.Error())
	}

	err = out.addProject(&cfg)

	return out, err
}

func userPolicy() (*Policy, error) {
	out := &Policy{
		keys: nil, project: witness.Policy{}, number: 0, asked: 0, listed: 0,
		chosen: false, projectPool: nil,
	}

	out.keys = strings.FieldsFunc(os.Getenv(envWitnessKeys), func(r rune) bool {
		return r == ',' || r == ' ' || r == '\n' || r == ';'
	})

	_, err := witness.NewPolicy(out.keys, 0)
	if err != nil {
		return nil, err //nolint:wrapcheck // core's error is the message
	}

	if text := os.Getenv(envWitnessQuorum); text != "" {
		out.number, err = strconv.Atoi(text)
		if err != nil || out.number < 0 {
			return nil, fmt.Errorf("%w: %s", witness.ErrQuorum, envWitnessQuorum)
		}
	}

	return out, nil
}

func (p *Policy) addProject(cfg *config.Config) error {
	all, err := witness.NewPolicy(cfg.WitnessKeys, 0)
	if err != nil {
		return err //nolint:wrapcheck // core's error is the message
	}

	p.project, p.asked, p.listed = all, all.Quorum(), all.Quorum()

	if cfg.WitnessQuorum == 0 {
		return nil
	}

	p.asked, p.chosen = cfg.WitnessQuorum, true
	p.projectPool = slices.Concat(p.keys, cfg.WitnessKeys)

	p.project, err = witness.NewPolicy(p.projectPool, p.asked)
	if errors.Is(err, witness.ErrQuorum) {
		return fmt.Errorf("%w: rtly.toml asks for a witness quorum of %d and lists %d in "+
			"witness_keys, so lower witness_quorum or add keys there",
			witness.ErrQuorum, p.asked, p.listed)
	}

	return err //nolint:wrapcheck // core's error is the message
}

func (p *Policy) active() bool { return p.number > 0 || len(p.keys) > 0 || p.project.Active() }

func (p *Policy) own(listed []string) (witness.Policy, error) {
	pool := p.keys

	if p.number > 0 {
		if len(pool) == 0 {
			pool = listed
		}

		pool = once(pool)
	}

	if p.number > len(pool) {
		return witness.Policy{}, p.ownUnmet(len(pool))
	}

	return witness.NewPolicy(pool, p.number) //nolint:wrapcheck // core's error is the message
}

func (p *Policy) ownUnmet(available int) error {
	whose := "witnesses rtly lists"
	if len(p.keys) > 0 {
		whose = "of your own witness keys"
	}

	why := fmt.Sprintf("and not that many %s have signed this checkpoint, so try again shortly "+
		"or lower your number", whose)

	switch {
	case p.number <= available:
	case len(p.keys) > 0:
		why = fmt.Sprintf("but you gave only %d witness keys and only those count, so add one "+
			"with --witness-key or lower your number", available)
	default:
		why = fmt.Sprintf("but rtly lists only %d, so give your own witness keys with "+
			"--witness-key or lower your number", available)
	}

	return unmetError(fmt.Sprintf("your own %s is %d %s", envWitnessQuorum, p.number, why))
}

func (p *Policy) projectUnmet() error {
	return unmetError(fmt.Sprintf("rtly.toml asks for a witness quorum of %d and lists %d in "+
		"witness_keys, and this checkpoint does not have that many yet, so try again shortly or "+
		"change witness_quorum or witness_keys there", p.asked, p.listed))
}

func (p *Policy) short(body []byte, trusted *trust) string {
	if p.number > 0 {
		pool := p.keys
		if len(pool) == 0 {
			pool = trusted.listed
		}

		if got := signers(body, trusted, pool, p.number); got < p.number {
			return waitsFor(p.number, envWitnessQuorum, got)
		}
	}

	if p.chosen {
		if got := signers(body, trusted, p.projectPool, p.asked); got < p.asked {
			return waitsFor(p.asked, config.FileName, got)
		}
	}

	return ""
}

// signers counts how many of pool signed body, up to most.
func signers(body []byte, trusted *trust, pool []string, most int) int {
	pool = once(pool)

	for number := min(most, len(pool)); number > 0; number-- {
		policy, err := witness.NewPolicy(pool, number)
		if err != nil {
			continue
		}

		for _, keys := range trusted.hubs {
			_, err = logcheck.Open(body, keys, policy)
			if err == nil {
				return number
			}
		}
	}

	return 0
}

func waitsFor(number int, where string, got int) string {
	noun := "witnesses"
	if number == 1 {
		noun = "witness"
	}

	return fmt.Sprintf("rtly waits for %d %s, as set in %s: %d so far", number, noun, where, got)
}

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

type unmetError string

func (e unmetError) Error() string { return ErrVerify.Error() + ": " + string(e) }

func (unmetError) Unwrap() []error { return []error{ErrVerify, witness.ErrUnmet} }
