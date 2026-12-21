package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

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

var errNoRecheck = errors.New(
	"re-checking runs the Rattle toolchain, which needs x86-64 Linux",
)

var errBazel = errors.New(
	"this version builds with Bazel, and rtly recheck runs antt packages only",
)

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

	local, err := fileHash(path)
	if err != nil {
		return err
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	return runRecheck(ctx, deps.stdout, client, anttRunner{path: path}, local, spec)
}

func fileHash(path string) (string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // path from LookPath
	if err != nil {
		return "", fmt.Errorf("read antt: %w", err)
	}

	sum := sha256.Sum256(data)

	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func runRecheck(
	ctx context.Context,
	out io.Writer,
	client *fetch.Client,
	runner recheck.Runner,
	local string,
	spec fetch.Spec,
) error {
	got, err := client.Fetch(ctx, ".", spec.Full()+"@"+spec.Version)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	file, err := client.VerifiedClaims(ctx, ".", spec, &got.Result)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	say.Printf(out, "%s@%s\n", spec.Full(), spec.Version)
	say.Printf(
		out,
		"Running the package's proofs with the installed toolchain on this machine. "+
			"This is not sandboxed.\n",
	)

	_, props, err := reproduce(ctx, runner, &got, file.Properties)
	if err != nil {
		return err
	}

	for idx := range file.Properties {
		say.Printf(
			out,
			"  %s: claimed %s, reproduced %s\n",
			safe(file.Properties[idx].Name),
			safe(file.Properties[idx].Status),
			status(props[idx]),
		)
	}

	verdict, err := client.Recheck(ctx, ".", spec, &got.Result)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	return report(out, &file, props, local, verdict)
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

	if claims.IsBazel(dir) {
		return "", nil, errBazel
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

func safeAll(names []string) string {
	quoted := make([]string, len(names))
	for idx, name := range names {
		quoted[idx] = safe(name)
	}

	return strings.Join(quoted, ", ")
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

func differing(mine, theirs []recheck.Property) []string {
	hub := make(map[string]bool, len(theirs))
	for _, prop := range theirs {
		hub[prop.Name] = prop.Proved
	}

	var lines []string

	for _, prop := range mine {
		proved, ok := hub[prop.Name]
		if !ok {
			lines = append(
				lines,
				fmt.Sprintf("  %s: missing from Rattlery's verdict", safe(prop.Name)),
			)
		} else if proved != prop.Proved {
			lines = append(lines, fmt.Sprintf(
				"  %s: Rattlery has %s, this check has %s",
				safe(
					prop.Name,
				),
				status(recheck.Property{Name: prop.Name, Proved: proved}),
				status(prop),
			))
		}
	}

	for _, prop := range theirs {
		if !slices.ContainsFunc(
			mine,
			func(own recheck.Property) bool { return own.Name == prop.Name },
		) {
			lines = append(lines, fmt.Sprintf(
				"  %s: in Rattlery's verdict but not in the claims", safe(prop.Name),
			))
		}
	}

	return lines
}

func report(
	out io.Writer,
	file *claims.Claims,
	props []recheck.Property,
	local string,
	verdict *recheck.Verdict,
) error {
	var problems []string

	mine, err := recheck.Differing(file.Properties, props)
	if err == nil && len(mine) > 0 {
		say.Printf(out, "a claimed proof did not reproduce here: %s\n", safeAll(mine))

		problems = append(problems, "a claimed proof did not reproduce")
	}

	if verdict == nil {
		say.Printf(
			out,
			"the log has no re-check of this version yet, so there is nothing to compare with\n",
		)

		return refusal(strings.Join(problems, "; "))
	}

	problems = append(problems, compareVerdict(out, file, props, local, verdict)...)

	return refusal(strings.Join(problems, "; "))
}

func compareVerdict(
	out io.Writer,
	file *claims.Claims,
	props []recheck.Property,
	local string,
	verdict *recheck.Verdict,
) []string {
	var problems []string

	line := fmt.Sprintf(
		"compiler: this machine %s, Rattlery %s",
		safe(local),
		safe(verdict.CompilerHash),
	)
	if file.CompilerHash != "" {
		line += ", publisher " + safe(file.CompilerHash)
	}

	say.Printf(out, "%s\n", line)

	if local != verdict.CompilerHash {
		say.Printf(out, "the compiler differs, so results are not comparable one to one\n")
	}

	theirs, err := recheck.Differing(file.Properties, verdict.Properties)
	if err == nil && len(theirs) > 0 {
		say.Printf(
			out,
			"Rattlery's verdict says a claimed proof did not reproduce: %s\n",
			safeAll(theirs),
		)

		problems = append(problems, "Rattlery's verdict says a claimed proof did not reproduce")
	}

	lines := differing(props, verdict.Properties)
	if len(lines) == 0 {
		say.Printf(out, "matches Rattlery's verdict\n")

		return problems
	}

	say.Printf(out, "differs from Rattlery's verdict:\n")

	for _, line := range lines {
		say.Printf(out, "%s\n", line)
	}

	return append(problems, "the result differs from Rattlery's verdict")
}
