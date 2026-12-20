// Package claims asks rattlec what a project proves.
package claims

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
)

const (
	tool     = "rattlec"
	maxClaim = 64 << 10
)

var (
	ErrNoRattlec = errors.New(
		"rattlec is not on PATH: publishing needs it to state what the project proves",
	)
	ErrBad = errors.New("rattlec gave claims the hub cannot take")
)

type Property struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

//nolint:tagliatelle // the hub's claims contract is snake_case
type Claims struct {
	Rattlec         string     `json:"rattlec"`
	CompilerHash    string     `json:"compiler_hash"`
	Properties      []Property `json:"properties"`
	UnprovedModules []string   `json:"unproved_modules"`
	Axioms          int        `json:"axioms"`
	Holes           int        `json:"holes"`
	ContractShare   float64    `json:"contract_share"`
}

// Gather is the one place that knows the rattlec command line. The real
// subcommand is not documented anywhere readable yet, so "claims --json" is a
// placeholder: a rattlec that does not know it makes publish refuse.
func Gather(ctx context.Context, dir string) ([]byte, error) {
	path, err := exec.LookPath(tool)
	if err != nil {
		return nil, ErrNoRattlec
	}

	args := []string{"claims", "--json"}
	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // path from LookPath
	cmd.Dir = dir

	var out, errs bytes.Buffer

	cmd.Stdout, cmd.Stderr = &out, &errs

	err = cmd.Run()
	if err != nil {
		return nil, fmt.Errorf("rattlec failed: %w: %s", err, bytes.TrimSpace(errs.Bytes()))
	}

	return Check(out.Bytes())
}

func Check(raw []byte) ([]byte, error) {
	var claims Claims

	err := json.Unmarshal(raw, &claims)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBad, err)
	}

	if claims.Rattlec == "" || claims.ContractShare < 0 || claims.ContractShare > 1 {
		return nil, fmt.Errorf("%w: missing version or bad contract_share", ErrBad)
	}

	if claims.Properties == nil {
		claims.Properties = []Property{}
	}

	if claims.UnprovedModules == nil {
		claims.UnprovedModules = []string{}
	}

	out, err := json.Marshal(claims)
	if err != nil {
		return nil, fmt.Errorf("encode claims: %w", err)
	}

	if len(out) > maxClaim {
		return nil, fmt.Errorf("%w: over 64 KiB", ErrBad)
	}

	return out, nil
}
