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
	localclaims "github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
)

const (
	anttTool    = "antt"
	statusProof = "proved"
	notProved   = "not proved"
)

var errNoRecheck = errors.New(
	"re-checking runs the Rattle toolchain, which needs x86-64 Linux",
)

var errNoBazel = errors.New(
	"this version builds with Bazel, and bazel is not on PATH: " + localclaims.BazelInstall,
)

var errCannotRun = errors.New("the package could not be run, so no proof was judged")

var errNoAntt = errors.New(
	"antt is not on PATH: install the Rattle toolchain with rtly toolchain install",
)

func recheckCmd(ctx context.Context, deps env, args []string) error {
	spec, err := fetch.ParseSpec(args[0])
	if err != nil || spec.Version == "" {
		return usageError(
			"recheck takes one package version. Usage: rtly recheck <github.com/owner/name>@<version>",
		)
	}

	if !deps.canPublish {
		return errNoRecheck
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	return runRecheck(
		ctx,
		deps.stdout,
		client,
		fetching(ctx, deps, installed(client.CacheDir)),
		spec,
	)
}

// fetching gets the toolchain first, unless a Bazel version could not run for want of bazel or gcc.
func fetching(ctx context.Context, deps env, pick picker) picker {
	return func(
		dir string, claimed []claims.Property, opts claims.Options,
	) (recheck.Runner, string, error) {
		if !recheck.UsesBazel(dir) || onPath(recheck.BazelProgram) && onPath("gcc") {
			always := func() bool { return true }

			err := fetchToolchain(ctx, deps, ".", always, 0, func(line string) {
				say.Printf(deps.stdout, "%s\n", line)
			})
			if err != nil {
				return nil, "", err
			}
		}

		runner, local, err := pick(dir, claimed, opts)
		if bazel, ok := runner.(*bazelRunner); ok {
			bazel.out, bazel.warn, bazel.ticks = deps.stdout, deps.errlog, deps.progress
		}

		return runner, local, err
	}
}

// picker gives the runner for an unpacked package and the hash of the compiler it runs.
type picker func(
	dir string, claimed []claims.Property, opts claims.Options,
) (recheck.Runner, string, error)

func installed(cache string) picker {
	return func(
		dir string, claimed []claims.Property, opts claims.Options,
	) (recheck.Runner, string, error) {
		if !recheck.UsesBazel(dir) {
			runner, local, err := anttOnPath()

			return runner, local, err
		}

		path, err := exec.LookPath(recheck.BazelProgram)
		if err != nil {
			return nil, "", errNoBazel
		}

		root, err := toolchain.DefaultRoot()
		if err != nil {
			return nil, "", err //nolint:wrapcheck // worded by toolchain
		}

		rattle := localclaims.OwnRattle()
		if rattle == "" {
			rattle, err = toolchain.Workspace(root)
			if err != nil {
				return nil, "", err //nolint:wrapcheck // worded by toolchain
			}
		}

		local, err := fileHash(filepath.Join(rattle, "build", "rattle"))
		if err != nil {
			return nil, "", err
		}

		return &bazelRunner{
			path: path, rattle: rattle, cache: filepath.Join(cache, "bazel"), claimed: claimed,
			opts: opts, out: nil, warn: nil, ticks: nil, free: nil, tick: 0,
		}, local, nil
	}
}

func anttOnPath() (anttRunner, string, error) {
	var none anttRunner

	path, err := exec.LookPath(anttTool)
	if err != nil {
		return none, "", errNoAntt
	}

	local, err := fileHash(path)
	if err != nil {
		return none, "", err
	}

	return anttRunner{path: path}, local, nil
}

func fileHash(path string) (string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // path from LookPath
	if err != nil {
		return "", fmt.Errorf("read the compiler: %w", err)
	}

	sum := sha256.Sum256(data)

	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func runRecheck(
	ctx context.Context,
	out io.Writer,
	client *fetch.Client,
	pick picker,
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

	ran, err := reproduce(ctx, pick, &got, file.Properties)
	if err != nil {
		return err
	}

	props, built := ran.props, ran.built
	skipped := unbuilt(file.Properties, built)

	for idx := range file.Properties {
		result := status(props[idx])
		if skipped[file.Properties[idx].Name] {
			result = "not checked"
		}

		say.Printf(
			out,
			"  %s: claimed %s, reproduced %s\n",
			safe(file.Properties[idx].Name),
			safe(file.Properties[idx].Status),
			result,
		)
	}

	if len(skipped) > 0 {
		say.Printf(out, "%d claims not checked: this check builds only the library %s\n",
			len(skipped), safe(built))
	}

	verdict, err := client.Recheck(ctx, ".", spec, &got.Result)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	return report(out, &file, props, skipped, ran.local, verdict)
}

// unbuilt names the claims of the libraries that the check of one Bazel library leaves out.
func unbuilt(claimed []claims.Property, built string) map[string]bool {
	out := map[string]bool{}

	for idx := range claimed {
		library, _, _ := strings.Cut(claimed[idx].Covers, "::")
		if built != "" && library != "" && library != built {
			out[claimed[idx].Name] = true
		}
	}

	return out
}

type reproduction struct {
	local string
	built string
	props []recheck.Property
}

func reproduce(
	ctx context.Context, pick picker, got *fetch.Fetched, claimed []claims.Property,
) (reproduction, error) {
	parent, err := os.MkdirTemp("", "rtly-recheck-")
	if err != nil {
		return reproduction{}, fmt.Errorf("make a temporary folder: %w", err)
	}

	defer os.RemoveAll(parent) //nolint:errcheck // a leftover temporary folder is harmless

	dir := filepath.Join(parent, "pkg")

	err = recheck.Unpack(got.Data, got.SHA256, dir)
	if err != nil {
		return reproduction{}, fetch.Fail( //nolint:wrapcheck // Fail words the refusal for the user
			fetch.ErrVerify, "unpack the archive: "+err.Error(),
		)
	}

	runner, local, err := pick(dir, claimed, claims.Options{StatedNames: got.Names})
	if err != nil {
		return reproduction{}, err
	}

	var built string

	if recheck.UsesBazel(dir) {
		built, _ = claims.Library(dir, claimed) //nolint:errcheck // the runner reports it
	}

	statuses, err := runner.Run(ctx, dir)
	if errors.Is(err, errStopped) {
		return reproduction{}, err //nolint:wrapcheck // already worded
	}

	if err != nil {
		return reproduction{}, fmt.Errorf("%w: %w", errCannotRun, err)
	}

	_, props, err := recheck.Check(claimed, statuses)
	if err != nil {
		return reproduction{}, fetch.Fail( //nolint:wrapcheck // Fail words the refusal for the user
			fetch.ErrRefused, "judge the claims: "+err.Error(),
		)
	}

	return reproduction{local: local, built: built, props: props}, nil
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

func differing(mine, theirs []recheck.Property, skipped map[string]bool) []string {
	hub := make(map[string]bool, len(theirs))
	for _, prop := range theirs {
		hub[prop.Name] = prop.Proved
	}

	var lines []string

	for _, prop := range mine {
		if skipped[prop.Name] {
			continue
		}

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
	skipped map[string]bool,
	local string,
	verdict *recheck.Verdict,
) error {
	var problems []string

	mine, err := recheck.Differing(file.Properties, props)
	mine = slices.DeleteFunc(mine, func(name string) bool { return skipped[name] })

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

	problems = append(problems, compareVerdict(out, file, props, skipped, local, verdict)...)

	return refusal(strings.Join(problems, "; "))
}

func compareVerdict(
	out io.Writer,
	file *claims.Claims,
	props []recheck.Property,
	skipped map[string]bool,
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

	lines := differing(props, verdict.Properties, skipped)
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
