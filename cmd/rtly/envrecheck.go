package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/core/claims"
	"github.com/rattlery/core/envrun"
	"github.com/rattlery/core/recheck"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/say"
)

const keyEnvironment = "environment"

type recheckEnvKey struct{}

// recheckEnv is how rtly recheck was asked to treat the package's environment.
type recheckEnv struct {
	// engine takes what the engine, the setup commands and the tests print.
	engine io.Writer
	skip   bool
}

func recheckWords() envWords {
	return envWords{
		then:     "so this re-check runs no tests in it.",
		noEngine: "No Docker or Podman, so this re-check runs no tests in the package's environment.",
	}
}

// recheckEnvironment runs the package's tests in its environment, after the proofs.
func recheckEnvironment(ctx context.Context, out io.Writer, pick picker, got *fetch.Fetched) error {
	asked := askedOfRecheck(ctx)
	if asked.skip {
		return nil
	}

	parent, err := os.MkdirTemp("", "rtly-env-")
	if err != nil {
		return fmt.Errorf("make a temporary folder: %w", err)
	}

	defer removeAll(parent)

	files := filepath.Join(parent, "files")

	_, err = archive.Extract(bytes.NewReader(got.Data), int64(len(got.Data)), got.SHA256, files)
	if err != nil {
		return fetch.Fail( //nolint:wrapcheck // Fail words the refusal for the user
			fetch.ErrVerify, "unpack the archive: "+err.Error(),
		)
	}

	// Without an antt project file the check is true, so only that kind of package has no tests.
	if !hasEnvFile(files) || !recheck.UsesBazel(files) {
		return nil
	}

	plan, reason := readPlan(ctx, out, files, recheckWords())
	if plan != nil {
		return plan.recheck(ctx, out, asked.engine, pick, got, parent)
	}

	if reason != "" {
		putEnvironment(out, unevaluatedReport(reason, "", ""))
	}

	return nil
}

func askedOfRecheck(ctx context.Context) recheckEnv {
	asked, set := ctx.Value(recheckEnvKey{}).(recheckEnv)
	if !set || asked.engine == nil {
		asked.engine = io.Discard
	}

	return asked
}

func unevaluatedReport(reason envrun.Reason, image, sum string) *envReport {
	return &envReport{
		Status: envrun.StatusUnevaluated, Reason: reason, Image: image, FileSHA256: sum,
		Digest: "", Time: "", Passed: 0, Failed: 0,
	}
}

func (p *envPlan) recheck(
	ctx context.Context, out, engineOut io.Writer, pick picker, got *fetch.Fetched, parent string,
) error {
	tests, err := p.buildTests(ctx, out, pick, got, parent)

	switch {
	case ctx.Err() != nil:
		return errStopped
	case err != nil:
		return err
	}

	report := unevaluatedReport(envrun.ReasonNoBuild, p.file.Image, p.sum)

	var why string

	if len(tests) > 0 {
		result := p.ran(ctx, out, engineOut, tests)
		if ctx.Err() != nil {
			return errStopped
		}

		why = p.sayResult(out, &result)
		report.took(&result)
	}

	report.Time = time.Now().UTC().Format(time.RFC3339)
	putEnvironment(out, report)

	if len(tests) == 0 {
		say.Printf(out, "%s\n", report.line())
	}

	if why != "" {
		return fmt.Errorf("%w in the package's environment (%s). To skip them, use --no-env",
			errTests, why)
	}

	return nil
}

func (e *envReport) took(result *envrun.Result) {
	e.Status, e.Reason, e.Digest = result.Status, result.Reason, result.Digest

	for _, test := range result.Tests {
		if test.Passed {
			e.Passed++
		} else {
			e.Failed++
		}
	}
}

func putEnvironment(out io.Writer, report *envReport) {
	if reply, ok := out.(replyWriter); ok {
		reply.reply[keyEnvironment] = report
	}
}

// buildTests builds the package as the re-check does and lists its tests.
func (p *envPlan) buildTests(
	ctx context.Context, out io.Writer, pick picker, got *fetch.Fetched, parent string,
) ([]envrun.Test, error) {
	work := filepath.Join(parent, "ws")

	err := recheck.Unpack(got.Data, got.SHA256, work)
	if err != nil {
		return nil, fmt.Errorf("unpack the archive: %w", err)
	}

	runner, _, err := pick(work, claims.Options{
		StatedNames: fetch.StatedNames(got.Index),
		RepoRules:   fetch.RepoRules(got.Index),
		Sources:     nil,
	})
	if err != nil {
		return nil, err
	}

	program := recheck.BazelProgram

	if own, ok := runner.(*bazelRunner); ok {
		program = own.path

		err = own.prepare(work)
		if err != nil {
			return nil, err
		}
	}

	environ := append(recheck.Env(parent), noWrapper)
	said := &tailBuffer{data: nil, limit: bazelOutput}
	bazel := func(verb string, args ...string) ([]byte, error) {
		argv := recheck.BazelCommand(filepath.Join(parent, "out"), verb, args...)
		argv[0] = program

		return p.host.bazel(ctx, work, environ, argv, said)
	}

	say.Printf(out, "Building the package's tests.\n")

	_, buildErr := bazel("build", "--keep_going", runfileLinks, "//...")

	tests, err := listTests(bazel, []string{runfileLinks})
	if err == nil && len(tests) == 0 {
		err = buildErr
	}

	if err != nil {
		say.Printf(out, "%s\n", say.Clean(strings.TrimSpace(string(said.tail(stderrTail)))))

		return nil, fmt.Errorf("%w: the package's tests did not build: %w", errTests, err)
	}

	return tests, nil
}
