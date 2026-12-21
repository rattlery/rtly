package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/core/recheck"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/say"
)

const (
	anttTool    = "antt"
	statusProof = "proved"
	notProved   = "not proved"
)

var errNoRecheck = errors.New("re-checking runs on x86-64 Linux only")

var errNoAntt = errors.New(
	"antt is not on PATH: install the Rattle toolchain with rtly toolchain install",
)

type anttRunner struct{ path string }

func (r anttRunner) Run(ctx context.Context, dir string) ([]recheck.Status, error) {
	args := []string{"report", dir, "--no-cache"}
	cmd := exec.CommandContext(ctx, r.path, args...) //nolint:gosec // path from LookPath

	var out, errs bytes.Buffer

	cmd.Stdout, cmd.Stderr = &out, &errs

	err := cmd.Run()
	if err != nil && out.Len() == 0 {
		return nil, fmt.Errorf("antt failed: %w: %s", err, bytes.TrimSpace(errs.Bytes()))
	}

	return recheck.ParseReport(out.Bytes()) //nolint:wrapcheck // core words its own errors
}

func recheckCmd(ctx context.Context, deps env, args []string) error {
	spec, err := fetch.ParseSpec(args[0])
	if err != nil || spec.Version == "" {
		return usageError(
			"recheck takes one package version. Usage: rtly recheck <owner/name>@<version>",
		)
	}

	if !deps.canPublish {
		return errNoRecheck
	}

	path, err := exec.LookPath(anttTool)
	if err != nil {
		return errNoAntt
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	return runRecheck(ctx, deps.stdout, client, anttRunner{path: path}, spec)
}

func runRecheck(
	ctx context.Context,
	out io.Writer,
	client *fetch.Client,
	runner recheck.Runner,
	spec fetch.Spec,
) error {
	got, err := client.Fetch(ctx, ".", spec.Full()+"@"+spec.Version)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	hubClaims, err := client.Claims(ctx, spec)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	claimed := make([]claims.Property, 0, len(hubClaims.Properties))
	for _, prop := range hubClaims.Properties {
		claimed = append(claimed, claims.Property{
			Name: prop.Name, Status: prop.Status, Says: "", Scope: "", Covers: "", Statement: "",
		})
	}

	outcome, props, err := reproduce(ctx, runner, &got, claimed)
	if err != nil {
		return err
	}

	say.Printf(out, "%s@%s\n", spec.Full(), spec.Version)

	for idx := range claimed {
		reproduced := notProved
		if props[idx].Proved {
			reproduced = statusProof
		}

		say.Printf(
			out,
			"  %s: claimed %s, reproduced %s\n",
			claimed[idx].Name,
			claimed[idx].Status,
			reproduced,
		)
	}

	logged, err := client.Recheck(ctx, ".", spec, strings.TrimPrefix(got.SHA256, "sha256:"))
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	return report(out, outcome, props, logged)
}

func reproduce(
	ctx context.Context, runner recheck.Runner, got *fetch.Fetched, claimed []claims.Property,
) (recheck.Outcome, []recheck.Property, error) {
	parent, err := os.MkdirTemp("", "rtly-recheck-")
	if err != nil {
		return "", nil, fmt.Errorf("make a temporary folder: %w", err)
	}

	defer os.RemoveAll(parent) //nolint:errcheck // a leftover temporary folder is harmless

	dir := filepath.Join(parent, "pkg")

	err = recheck.Unpack(got.Data, got.SHA256, dir)
	if err != nil {
		return "", nil, fetch.Fail( //nolint:wrapcheck // Fail words the refusal for the user
			fetch.ErrVerify, "unpack the archive: "+err.Error(),
		)
	}

	statuses, err := runner.Run(ctx, dir)
	if err != nil {
		return "", nil, fetch.Fail( //nolint:wrapcheck // Fail words the refusal for the user
			fetch.ErrRefused, "run the Rattle toolchain: "+err.Error(),
		)
	}

	outcome, props, err := recheck.Check(claimed, statuses)
	if err != nil {
		return "", nil, fetch.Fail( //nolint:wrapcheck // Fail words the refusal for the user
			fetch.ErrRefused, "judge the claims: "+err.Error(),
		)
	}

	return outcome, props, nil
}

func report(
	out io.Writer, outcome recheck.Outcome, props []recheck.Property, logged *fetch.LoggedRecheck,
) error {
	proved := 0

	for _, prop := range props {
		if prop.Proved {
			proved++
		}
	}

	var problems []string

	if outcome == recheck.Differ {
		problems = append(problems, "a claimed proof did not reproduce")
	}

	switch {
	case logged == nil:
		say.Printf(out, "no verdict from Rattlery yet\n")
	case logged.Result != string(outcome) || logged.Proved != proved || logged.Total != len(props):
		say.Printf(
			out,
			"differs from Rattlery's verdict: it logged %s with %d of %d proved, this check gave %s with %d of %d\n",
			logged.Result,
			logged.Proved,
			logged.Total,
			outcome,
			proved,
			len(props),
		)

		problems = append(problems, "the result differs from Rattlery's verdict")
	default:
		say.Printf(
			out,
			"matches Rattlery's verdict (%s, %d of %d proved)\n",
			outcome,
			proved,
			len(props),
		)
	}

	if len(problems) == 0 {
		return nil
	}

	return fetch.Fail( //nolint:wrapcheck // Fail words the refusal for the user
		fetch.ErrRefused, problems[0],
	)
}
