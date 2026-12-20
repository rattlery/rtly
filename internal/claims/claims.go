// Package claims gathers what a project proves, from the antt checker or a Bazel build.
package claims

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const (
	statusProved  = "proved"
	statusAssumed = "assumed"
	tool          = "antt"
	maxClaim      = 64 << 10
)

var (
	ErrNoAntt = errors.New(
		"antt is not on PATH: install the Rattle toolchain; publish needs x86-64 Linux",
	)
	ErrBad = errors.New("antt gave a report the hub cannot take")
)

type Property struct {
	Name      string `json:"name"`
	Status    string `json:"status"`
	Says      string `json:"says,omitempty"`
	Scope     string `json:"scope,omitempty"`
	Covers    string `json:"covers,omitempty"`
	Statement string `json:"statement,omitempty"`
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

type declaration struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

type holes struct {
	Declarations int `json:"declarations"`
}

type module struct {
	Name    string `json:"name"`
	Verdict string `json:"verdict"`
}

//nolint:tagliatelle // antt's report keys are snake_case
type report struct {
	Antt         any           `json:"antt"`
	KernelBuild  any           `json:"kernel_build"`
	Axioms       []any         `json:"axioms"`
	Declarations []declaration `json:"declarations"`
	Modules      []module      `json:"modules"`
	Holes        holes         `json:"holes"`
}

func Gather(ctx context.Context, dir string) ([]byte, error) {
	if IsBazel(dir) {
		return GatherBazel(ctx, dir, ExecBazel)
	}

	path, err := exec.LookPath(tool)
	if err != nil {
		return nil, ErrNoAntt
	}

	args := []string{"report", dir, "--no-cache"}
	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // path from LookPath

	var out, errs bytes.Buffer

	cmd.Stdout, cmd.Stderr = &out, &errs

	err = cmd.Run()
	if err != nil && out.Len() == 0 {
		return nil, fmt.Errorf("antt failed: %w: %s", err, bytes.TrimSpace(errs.Bytes()))
	}

	binary, err := os.ReadFile(path) //nolint:gosec // path from LookPath
	if err != nil {
		return nil, fmt.Errorf("hash antt: %w", err)
	}

	sum := sha256.Sum256(binary)

	return Convert(out.Bytes(), "sha256:"+hex.EncodeToString(sum[:]))
}

func Convert(raw []byte, compilerHash string) ([]byte, error) {
	var rep report

	err := json.Unmarshal(raw, &rep)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBad, err)
	}

	claims := Claims{
		Rattlec:         version(&rep),
		CompilerHash:    compilerHash,
		Properties:      []Property{},
		UnprovedModules: []string{},
		Axioms:          len(rep.Axioms),
		Holes:           rep.Holes.Declarations,
		ContractShare:   0,
	}

	proved := 0

	for _, decl := range rep.Declarations {
		status := property(decl.Status)
		if status == statusProved {
			proved++
		}

		claims.Properties = append(
			claims.Properties,
			Property{
				Name:      decl.Name,
				Status:    status,
				Says:      "",
				Scope:     "",
				Covers:    "",
				Statement: "",
			},
		)
	}

	if len(rep.Declarations) > 0 {
		claims.ContractShare = float64(proved) / float64(len(rep.Declarations))
	}

	for _, mod := range rep.Modules {
		if mod.Verdict != "accepted" {
			claims.UnprovedModules = append(claims.UnprovedModules, mod.Name)
		}
	}

	return encode(&claims)
}

func version(rep *report) string {
	parts := []string{}

	if rep.Antt != nil {
		parts = append(parts, fmt.Sprint(rep.Antt))
	}

	if rep.KernelBuild != nil {
		parts = append(parts, "kernel "+fmt.Sprint(rep.KernelBuild))
	}

	return strings.Join(parts, " ")
}

func property(status string) string {
	switch status {
	case "admitted", "accepted":
		return statusProved
	case "axiom":
		return statusAssumed
	default:
		return "failed"
	}
}

func encode(claims *Claims) ([]byte, error) {
	if claims.Rattlec == "" {
		return nil, fmt.Errorf("%w: no antt version in the report", ErrBad)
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
