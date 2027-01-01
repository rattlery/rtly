package main

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/goals"
)

type proverKey struct{}

// claimsRun is the proof report of one rtly claims, made from its own build.
type claimsRun struct {
	answer *answer
	events string
	flags  []string
}

func claimsFolder(words []string, report string) (string, error) {
	if len(words) > 1 {
		return "", usageError("Usage: rtly claims [--json] [--report] [dir]")
	}

	dir := cmp.Or(strings.Join(words, ""), ".")
	if report != "" {
		dropReport(reportRoot(dir))
	}

	return dir, nil
}

func claimsOf(
	ctx context.Context, deps env, target claimsTarget, report string,
) (claims.Report, error) {
	if report != "" {
		return reportedClaims(ctx, deps, target.dir)
	}

	return gatherClaims(ctx, target.dir)
}

func gatherClaims(ctx context.Context, dir string) (claims.Report, error) {
	if run, faked := ctx.Value(proverKey{}).(claims.Runner); faked {
		return claims.GatherBazel(ctx, dir, run) //nolint:wrapcheck // worded by claims
	}

	return claims.Gather(ctx, dir) //nolint:wrapcheck // worded by claims
}

// reportedClaims gathers the claims and writes the report of that build, also when it failed.
func reportedClaims(ctx context.Context, deps env, dir string) (claims.Report, error) {
	root := reportRoot(dir)

	events, err := os.CreateTemp("", "rtly-events-*.json")
	if err != nil {
		return claims.Report{}, usageError(
			"cannot make the file for Bazel's record: " + err.Error(),
		)
	}

	_ = events.Close()                              //nolint:errcheck // nothing was written
	defer func() { _ = os.Remove(events.Name()) }() //nolint:errcheck // a temporary file

	run := &claimsRun{
		answer: &answer{
			said: &strings.Builder{}, root: root, ran: false,
			report: goals.Report{
				Left: nil, Nothing: "",
				At: time.Now(), Raw: "", Goals: nil, Errors: nil, Tests: nil, Targets: nil,
				Files: nil, Complete: false, CutOff: false, CheckTimes: nil,
			},
		},
		events: events.Name(),
		flags:  nil,
	}
	raw := ""

	got, failed := gatherClaims(claims.Watching(ctx, &claims.Watch{
		Flags: []string{eventsFlag + run.events, keepGoing, allActions},
		Said: func(args []string, out string) {
			raw += colourCodes.ReplaceAllString(strings.ReplaceAll(out, "\r", ""), "")
			run.flags = slices.DeleteFunc(slices.Clone(args[1:]), func(arg string) bool {
				return !strings.HasPrefix(arg, "-")
			})
			run.answer.read(raw)
		},
	}), dir)

	// A run that failed before it built anything leaves no report.
	if ctx.Err() != nil || !run.answer.ran && failed != nil && !noLibrary(failed) {
		return got, failed
	}

	run.finish(ctx, failed)

	// The exit code stays that of the claims.
	deps.stdout = deps.errlog.Writer()

	err = writeCheckReport(deps, run.answer)
	if err != nil {
		deps.errlog.Printf("Warning: %s", err)
	}

	return got, failed
}

// finish adds what the run did to its answer.
func (r *claimsRun) finish(ctx context.Context, failed error) {
	if !r.answer.ran {
		r.nothingBuilt(ctx)

		return
	}

	r.answer.tested(cmdTest, r.answer.report.Raw, r.events)

	var exit interface{ ExitCode() int }
	if errors.As(failed, &exit) && exit.ExitCode() != bazelBuildFailed {
		r.answer.cutShort()
	}

	if failed == nil {
		record := readRecord(r.events)
		r.proofs(ctx, &record)
	}
}

// noLibrary says whether core refused the project for having nothing to claim.
func noLibrary(err error) bool {
	_, after, found := strings.Cut(err.Error(), "there is no rattle_library")

	// With a label behind it, one library that another names is missing.
	return found && !strings.HasPrefix(after, " //")
}

// nothingBuilt reports a project with no rattle_library, which claims builds nothing of.
func (r *claimsRun) nothingBuilt(ctx context.Context) {
	if _, bazel := projectOf(r.answer.root); bazel {
		r.proofs(ctx, &buildRecord{read: true}) //nolint:exhaustruct_v5 // nothing was built
	}

	r.answer.ran = true
	r.answer.report.Nothing = nothingChecked + ", as there is no rattle_library here"
}

func (r *claimsRun) proofs(ctx context.Context, record *buildRecord) {
	todo := job{
		command: cmdCheck, root: r.answer.root, extra: nil, env: nil,
		read: &readArgs{
			targets: nil, excluded: nil, only: nil, option: "", hint: "", proofsOnly: true,
		},
	}
	proved := askProofs(ctx, todo, r.flags).within(record)

	r.answer.proved(proved)
	r.answer.timed(record)
	r.answer.narrowedTo(todo.read, proved)
}

func reportRoot(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir
	}

	root, _ := projectOf(abs)
	if root == "" {
		return abs
	}

	return root
}

// dropReport takes away the report of an earlier run, which would pass for this one's.
func dropReport(root string) {
	project, err := os.OpenRoot(root)
	if err != nil {
		return
	}

	defer func() { _ = project.Close() }() //nolint:errcheck // nothing is held open

	for _, name := range []string{"report.md", "report.json", "report.sarif"} {
		old := path.Join(".rtly", "report", name)
		_ = project.Remove(old) //nolint:errcheck // there may be none
	}
}
