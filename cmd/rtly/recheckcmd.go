package main

import (
	"cmp"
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
	"github.com/rattlery/rtly/internal/agent"
	localclaims "github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
)

const (
	anttTool    = "antt"
	statusProof = "proved"
	notProved   = "not proved"

	matchIncomplete matched = "incomplete"
)

var errNoRecheck = errors.New(
	"re-checking runs the Rattle toolchain, which needs x86-64 Linux",
)

var errNoBazel = errors.New(
	"this version builds with Bazel, and bazel is not on PATH: " + localclaims.BazelInstall,
)

var errNoGCC = errors.New(
	"this version builds with Bazel, which needs gcc, and gcc is not on PATH. " +
		"To install it: " + localclaims.GCCInstall,
)

var errCannotRun = errors.New("the package could not be run, so no proof was judged")

var errNotChecked = errors.New("a claimed proof could not be checked")

var errNoAntt = errors.New(
	"antt is not on PATH: install the Rattle toolchain with rtly toolchain install",
)

func recheckCmd(ctx context.Context, deps env, args []string) error {
	skip := slices.Contains(args, flagNoEnv)
	args = slices.DeleteFunc(
		slices.Clone(args),
		func(word string) bool { return word == flagNoEnv },
	)
	wrong := usageError(
		"recheck takes one package. Usage: rtly recheck <github.com/owner/name[@version]>",
	)

	if len(args) != 1 {
		return wrong
	}

	spec, err := fetch.ParseSpec(strings.TrimSuffix(args[0], "@latest"))
	if err != nil {
		return wrong
	}

	if !deps.canPublish {
		return fmt.Errorf("%w: run rtly recheck %s %s", errNoRecheck, args[0], onLinux(ctx))
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	ctx = context.WithValue(ctx, recheckEnvKey{},
		recheckEnv{engine: deps.errlog.Writer(), skip: skip})

	return runRecheck(
		ctx,
		deps.stdout,
		client,
		fetching(ctx, deps, installed(client.CacheDir)),
		spec,
	)
}

func missingBuildTools() error {
	bazel, gcc := onPath(recheck.BazelProgram), onPath("gcc")

	switch {
	case !bazel && !gcc:
		return fmt.Errorf("%w. %w", errNoBazel, errNoGCC)
	case !bazel:
		return errNoBazel
	case !gcc:
		return errNoGCC
	default:
		return nil
	}
}

// fetching gets the toolchain first, unless a Bazel version could not run for want of bazel or gcc.
func fetching(ctx context.Context, deps env, pick picker) picker {
	return func(
		dir string, opts claims.Options,
	) (prover, string, error) {
		if !recheck.UsesBazel(dir) || missingBuildTools() == nil {
			always := func() bool { return true }

			err := fetchToolchain(ctx, deps, ".", always, 0, func(line string) {
				say.Printf(deps.stdout, "%s\n", line)
			})
			if err != nil {
				return nil, "", err
			}
		}

		runner, local, err := pick(dir, opts)
		if bazel, ok := runner.(*bazelRunner); ok {
			bazel.out, bazel.warn, bazel.ticks = deps.stdout, deps.errlog, deps.progress
		}

		return runner, local, err
	}
}

// picker gives the runner for an unpacked package and the hash of the compiler it runs.
type picker func(
	dir string, opts claims.Options,
) (prover, string, error)

func installed(cache string) picker {
	return func(
		dir string, opts claims.Options,
	) (prover, string, error) {
		if !recheck.UsesBazel(dir) {
			runner, local, err := anttOnPath()

			return runner, local, err
		}

		err := missingBuildTools()
		if err != nil {
			return nil, "", err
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
				if agent.LocalCompiler() {
					return nil, "", localclaims.ErrNoOwn
				}

				return nil, "", cmp.Or(localclaims.PathOnly(), err)
			}
		}

		local, err := fileHash(filepath.Join(rattle, "build", "rattle"))
		if err != nil {
			return nil, "", err
		}

		return &bazelRunner{
			path: path, rattle: rattle, cache: filepath.Join(cache, "bazel"),
			opts: opts, out: nil, warn: nil, ticks: nil, free: nil, memory: nil, tick: 0, limit: 0,
		}, local, nil
	}
}

func anttOnPath() (anttRunner, string, error) {
	var none anttRunner

	path, err := localclaims.Antt()
	if errors.Is(err, localclaims.ErrNoOwn) {
		return none, "", localclaims.ErrNoOwn
	}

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
	asked := spec.Full()
	if spec.Version != "" {
		asked += "@" + spec.Version
	}

	got, err := client.Fetch(ctx, ".", asked)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	if spec.Version == "" {
		spec.Version = got.Version
		say.Printf(out, "No version named, so this re-checks the latest, %s.\n", spec.Version)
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

	sayClaims(out, spec, file.Properties, ran.results)

	sayShape(out, &file, &ran)

	verdict, err := client.Recheck(ctx, ".", spec, &got.Result)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	err = report(out, &file, &ran, verdict)

	envErr := recheckEnvironment(ctx, out, pick, &got)

	if err != nil {
		return err
	}

	return envErr
}

type claimJSON struct {
	Name       string `json:"name"`
	Claimed    string `json:"claimed"`
	Reproduced string `json:"reproduced"`
	Reason     string `json:"reason,omitempty"`
}

func sayClaims(out io.Writer, spec fetch.Spec, claimed []claims.Property, results []judged) {
	rows := make([]claimJSON, 0, len(claimed))

	for idx := range claimed {
		row := claimJSON{
			Name: claimed[idx].Name, Claimed: claimed[idx].Status,
			Reproduced: results[idx].outcome.reproduced(), Reason: "",
		}
		say.Printf(out, "  %s: claimed %s, reproduced %s\n",
			safe(row.Name), safe(row.Claimed), row.Reproduced)

		if doubt := results[idx].doubt; doubt != "" {
			row.Reason = fmt.Sprintf(
				"claim %s is not proved, since %s, in the claims.json of a new version",
				safe(row.Name), doubt,
			)
			say.Printf(out, "    %s\n", row.Reason)
		}

		rows = append(rows, row)
	}

	if reply, ok := out.(replyWriter); ok {
		reply.reply[keyName], reply.reply[cmdVersion] = spec.Full(), spec.Version
		reply.reply["claims"] = rows
	}
}

type reproduction struct {
	local   string
	libs    []libraryRun
	results []judged
	shape   sourceShape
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

	opts := claims.Options{
		StatedNames: fetch.StatedNames(got.Index),
		RepoRules:   fetch.RepoRules(got.Index),
		Sources:     nil,
	}

	runner, local, err := pick(dir, opts)
	if err != nil {
		return reproduction{}, err
	}

	// Read before the runner writes its own files into the folder.
	shape := readShape(dir, opts)

	libs, err := proofs(ctx, runner, dir)
	if err != nil {
		return reproduction{}, err
	}

	libs = append(libs, shape.leftOut()...)

	results, err := judge(claimed, libs)
	if err != nil {
		return reproduction{}, fetch.Fail( //nolint:wrapcheck // Fail words the refusal for the user
			fetch.ErrRefused, "judge the claims: "+err.Error(),
		)
	}

	return reproduction{local: local, libs: libs, results: results, shape: shape}, nil
}

func (o outcome) reproduced() string {
	if o == notChecked {
		return "not checked"
	}

	return status(recheck.Property{Name: "", Proved: o == held})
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

func differing(
	claimed []claims.Property, mine []judged, theirs []recheck.Property,
) []string {
	hub := make(map[string][]bool, len(theirs))
	for _, prop := range theirs {
		hub[prop.Name] = append(hub[prop.Name], prop.Proved)
	}

	var lines []string

	for idx := range claimed {
		name, own := claimed[idx].Name, mine[idx].outcome

		left := hub[name]
		if len(left) > 0 {
			hub[name] = left[1:]
		}

		switch {
		case own == notChecked:
		case len(left) == 0:
			lines = append(lines, fmt.Sprintf("  %s: missing from Rattlery's verdict", safe(name)))
		case left[0] != (own == held):
			lines = append(lines, fmt.Sprintf(
				"  %s: Rattlery has %s, this check has %s",
				safe(name), status(recheck.Property{Name: name, Proved: left[0]}), own.reproduced(),
			))
		default:
		}
	}

	for _, prop := range theirs {
		if len(hub[prop.Name]) > 0 {
			lines = append(lines, fmt.Sprintf(
				"  %s: in Rattlery's verdict but not in the claims", safe(prop.Name),
			))

			delete(hub, prop.Name)
		}
	}

	return lines
}

func report(
	out io.Writer, file *claims.Claims, ran *reproduction, verdict *recheck.Verdict,
) error {
	var problems []string

	end := endingOf(file.Properties, ran.libs, ran.results)

	sayTestsOpen(out, ran.libs)

	if len(end.failed) > 0 {
		say.Printf(out, "a claimed proof did not reproduce here: %s\n", safeAll(end.failed))

		problems = append(problems, "a claimed proof did not reproduce")
	}

	if len(end.open) > 0 {
		say.Printf(out, "%s here: %s\n", errNotChecked.Error(), safeAll(end.open))
	}

	if verdict == nil {
		sayMatch(out, "no_recheck")
		say.Printf(
			out,
			"the log has no re-check of this version yet, so there is nothing to compare with\n",
		)
	} else {
		problems = append(problems, compareVerdict(out, file, ran, verdict)...)
	}

	if len(problems) == 0 && len(end.open) > 0 {
		return fmt.Errorf("%w: %s", errNotChecked, strings.Join(end.reasons, "; "))
	}

	return refusal(strings.Join(problems, "; "))
}

func sayTestsOpen(out io.Writer, libs []libraryRun) {
	var failed []string

	for idx := range libs {
		if lib := &libs[idx]; len(lib.tests) > 0 {
			say.Printf(out, "Every proof of %s passed. %s\n",
				lib.label(), localclaims.TestsNote(lib.tests))

			failed = append(failed, lib.tests...)
		}
	}

	if reply, ok := out.(replyWriter); ok && len(failed) > 0 {
		reply.reply["tests_failed"] = failed
	}
}

func compareVerdict(
	out io.Writer, file *claims.Claims, ran *reproduction, verdict *recheck.Verdict,
) []string {
	var problems []string

	line := fmt.Sprintf(
		"compiler: this machine %s, Rattlery %s",
		safe(ran.local),
		safe(verdict.CompilerHash),
	)
	if file.CompilerHash != "" {
		line += ", publisher " + safe(file.CompilerHash)
	}

	say.Printf(out, "%s\n", line)

	if ran.local != verdict.CompilerHash {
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

	lines := differing(file.Properties, ran.results, verdict.Properties)
	if len(lines) == 0 {
		say.Printf(out, "%s\n", agreement(out, ran.results))

		return problems
	}

	sayMatch(out, "differs")

	say.Printf(out, "differs from Rattlery's verdict:\n")

	for _, line := range lines {
		say.Printf(out, "%s\n", line)
	}

	return append(problems, "the result differs from Rattlery's verdict")
}

// sayMatch tells a --json reply how the result compares with Rattlery's own re-check.
func sayMatch(out io.Writer, word matched) {
	if reply, ok := out.(replyWriter); ok {
		reply.reply["rattlery_recheck"] = word
	}
}

// matched is the word a reply gives for that comparison.
type matched string

// agreement gives the line for a reader, and the word to a reply.
func agreement(out io.Writer, results []judged) string {
	checked := func(one judged) bool { return one.outcome != notChecked }
	open := func(one judged) bool { return !checked(one) || one.counts && one.outcome != held }

	switch {
	case !slices.ContainsFunc(results, checked):
		sayMatch(out, matchIncomplete)

		return "nothing was checked here to compare with Rattlery's verdict"
	case slices.ContainsFunc(results, open):
		sayMatch(out, matchIncomplete)

		return "Rattlery's verdict says the same of every claim checked here"
	default:
		sayMatch(out, "matches")

		return "matches Rattlery's verdict"
	}
}
