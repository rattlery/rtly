package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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

	claimed, err := client.VerifiedClaims(ctx, ".", spec, &got.Result)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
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
			safe(claimed[idx].Name),
			safe(claimed[idx].Status),
			reproduced,
		)
	}

	verdict, err := client.Recheck(ctx, ".", spec, strings.TrimPrefix(got.SHA256, "sha256:"))
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	return report(out, outcome, props, claimed, verdict)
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

func safe(text string) string {
	return strings.Trim(strconv.Quote(text), `"`)
}

func differing(mine, theirs []recheck.Property) []string {
	hub := make(map[string]bool, len(theirs))
	for _, prop := range theirs {
		hub[prop.Name] = prop.Proved
	}

	var lines []string

	for _, prop := range mine {
		if hub[prop.Name] != prop.Proved {
			lines = append(lines, fmt.Sprintf(
				"  %s: Rattlery has %s, this check has %s",
				safe(
					prop.Name,
				),
				status(recheck.Property{Name: prop.Name, Proved: hub[prop.Name]}),
				status(prop),
			))
		}
	}

	return lines
}

func status(prop recheck.Property) string {
	if prop.Proved {
		return statusProof
	}

	return notProved
}

func refusal(msg string) error {
	if msg == "" {
		return nil
	}

	err := fetch.Fail(fetch.ErrRefused, msg)

	return err //nolint:wrapcheck // Fail words the refusal for the user
}

func report(
	out io.Writer,
	outcome recheck.Outcome,
	props []recheck.Property,
	claimed []claims.Property,
	verdict *recheck.Verdict,
) error {
	problem := ""
	if outcome == recheck.Differ {
		problem = "a claimed proof did not reproduce"
	}

	if verdict == nil {
		say.Printf(out, "no verdict from Rattlery yet, so there is nothing to compare with\n")

		return refusal(problem)
	}

	_, err := recheck.Compare(claimed, verdict.Properties)

	lines := differing(props, verdict.Properties)
	if err != nil || len(lines) > 0 {
		say.Printf(out, "differs from Rattlery's verdict:\n")

		for _, line := range lines {
			say.Printf(out, "%s\n", line)
		}

		if err != nil {
			say.Printf(out, "  Rattlery's properties are not the claimed ones\n")
		}

		return refusal("the result differs from Rattlery's verdict")
	}

	say.Printf(out, "matches Rattlery's verdict\n")

	return refusal(problem)
}
