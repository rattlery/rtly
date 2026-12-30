package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/core/claims"
	"github.com/rattlery/core/envfile"
	"github.com/rattlery/core/envrun"
	"github.com/rattlery/core/recheck"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/say"
)

const (
	keyEnvironment = "environment"
	diskFullText   = "No space left on device"
)

var errBuildDiskFull = errors.New("the disk filled while the tests built")

// buildFault tells a build that gives no verdict, which says nothing against the package.
func buildFault(said string, tests []envrun.Test, listed, built error) error {
	full := strings.Contains(said, diskFullText)
	if listed == nil && built != nil && (full || len(tests) == 0 ||
		slices.ContainsFunc(tests, withoutRunfiles)) {
		listed = built
	}

	switch {
	case listed == nil:
		return nil
	case full:
		return errBuildDiskFull
	default:
		return fmt.Errorf("%w: the package's tests did not build: %w", errTests, listed)
	}
}

// Bazel makes the runfiles of a test that did not build, with links that lead nowhere.
func withoutRunfiles(test envrun.Test) bool {
	err := filepath.WalkDir(test.Runfiles, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.Type()&fs.ModeSymlink == 0 {
			return err
		}

		_, err = os.Stat(path)

		return err //nolint:wrapcheck // read only by errors.Is
	})

	return errors.Is(err, fs.ErrNotExist)
}

type recheckEnvKey struct{}

// recheckEnv is how rtly recheck was asked to treat the package's environment.
type recheckEnv struct {
	// engine takes what the engine, the setup commands and the tests print.
	engine io.Writer
	// ticks counts up while the tests build, and is nil where nobody watches.
	ticks io.Writer
	skip  bool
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

	if !hasEnvFile(files) {
		return nil
	}

	words := recheckWords()

	switch {
	// Without an antt project file the check is true, so only that kind of package is not Bazel's.
	case !recheck.UsesBazel(files):
		say.Printf(out, "rtly: environments need a Bazel project, %s\n", words.then)
		putEnvironment(out, unevaluatedReport(envrun.ReasonUnsupported, "", ""))

		return nil
	case agent.Offline():
		say.Printf(out, "rtly: --offline runs no setup of %s, %s\n", envfile.Path, words.then)
		putEnvironment(out, unevaluatedReport("", "", ""))

		return nil
	}

	plan, reason := readPlan(ctx, out, files, words)
	if plan != nil {
		return plan.recheck(ctx, out, asked, pick, got, parent)
	}

	putEnvironment(out, unevaluatedReport(reason, "", ""))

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
	ctx context.Context, out io.Writer, asked recheckEnv, pick picker,
	got *fetch.Fetched, parent string,
) error {
	tests, err := p.buildTests(ctx, out, asked.ticks, pick, got, parent)
	report := unevaluatedReport(envrun.ReasonNoBuild, p.file.Image, p.sum)

	switch {
	case ctx.Err() != nil:
		return errStopped
	case errors.Is(err, errBuildDiskFull):
		report.Reason = envrun.ReasonDiskFull
		putEnvironment(out, report)
		say.Printf(out, "%s\n", unevaluatedLine(localText(report.Reason)))

		return nil
	case errors.Is(err, errTests):
		putEnvironment(out, report)
		say.Printf(out, "%s\n", unevaluatedLine("the package's tests did not build"))

		return nil
	case err != nil:
		report.Reason = envrun.ReasonOurFault
		putEnvironment(out, report)
		say.Printf(out, "rtly: %s\n%s\n", safe(err.Error()),
			unevaluatedLine("this machine could not build them"))

		return nil
	}

	var why string

	if len(tests) > 0 {
		result := p.ran(ctx, out, asked.engine, tests)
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

	// A run without a verdict leaves the re-check with the exit code of its proofs.
	if why != "" && failedRun(report.Reason) {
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
	ctx context.Context, out, ticks io.Writer, pick picker, got *fetch.Fetched, parent string,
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

	done := showElapsed(ticks, 0)

	_, buildErr := bazel("build", "--keep_going", runfileLinks, "//...")

	tests, err := listTests(bazel, []string{runfileLinks})

	done()

	err = buildFault(string(said.tail(bazelOutput)), tests, err, buildErr)
	if err != nil {
		say.Printf(out, "%s\n", say.Clean(strings.TrimSpace(string(said.tail(stderrTail)))))

		return nil, err
	}

	return tests, nil
}
