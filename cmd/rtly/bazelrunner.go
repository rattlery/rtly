package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/core/recheck"
	localclaims "github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/say"
)

const (
	bazelOutput = 4 << 20
	ownerFile   = 0o600
	ownerDir    = 0o700
	buildNeeds  = 11_000_000_000
	diskNearly  = 1_000_000_000
	gigabyte    = 1e9
	buildTick   = 5 * time.Second
)

var errBazelFailed = errors.New("bazel failed without Rattle refusing a proof")

var errKilled = errors.New(
	"the build was killed before it finished, most often because the memory ran out",
)

var errNoCompiler = errors.New(
	"no C compiler in /usr/local/bin, /usr/bin or /bin, the only places recheck looks: " +
		"install gcc (Debian and Ubuntu: sudo apt install gcc, Fedora: sudo dnf install gcc)",
)

var errTimeLimit = errors.New("the build passed the time limit")

type bazelRunner struct {
	out    io.Writer
	ticks  io.Writer
	warn   *log.Logger
	free   func(string) (uint64, bool)
	memory func(string) bool
	opts   claims.Options
	path   string
	rattle string
	cache  string
	tick   time.Duration
	limit  time.Duration
}

func (r *bazelRunner) prove(ctx context.Context, dir string) ([]libraryRun, error) {
	bundle, err := claims.Package(dir, r.opts)
	if err != nil {
		return nil, fmt.Errorf("plan the build: %w", err)
	}

	err = r.prepare(dir)
	if err != nil {
		return nil, err
	}

	return r.build(ctx, dir, bundle.Libraries)
}

func (r *bazelRunner) build(
	ctx context.Context, dir string, plans []claims.Plan,
) ([]libraryRun, error) {
	room := r.buildRoom()

	home, err := os.MkdirTemp(room, "rtly-bazel-home-")
	if err != nil {
		return nil, fmt.Errorf("make the bazel output folder: %w", err)
	}

	defer removeAll(home)

	raiseLimits()
	r.announce(ctx, room)

	done := r.showElapsed()
	defer done()

	libs := make([]libraryRun, 0, len(plans))

	// One build per library, as the hub does, so a refused proof does not hide the others.
	for idx := range plans {
		lib := r.buildLibrary(ctx, dir, home, &plans[idx])
		if ctx.Err() != nil {
			return nil, errStopped
		}

		libs = append(libs, lib)
	}

	return libs, nil
}

func (r *bazelRunner) buildLibrary(
	ctx context.Context, dir, home string, plan *claims.Plan,
) libraryRun {
	limit := cmp.Or(r.limit, anttWallClock)

	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	argv := recheck.BazelCommand(
		filepath.Join(home, "out"), recheck.BazelVerb(plan), recheck.BazelTargets(plan)...,
	)
	cmd := exec.CommandContext(limited, r.path, argv[1:]...) //nolint:gosec // path from LookPath
	cmd.Dir = dir

	cmd.Env = append(recheck.Env(home), noWrapper)
	cmd.WaitDelay = anttWaitDelay
	ownGroup(cmd)

	errs := &tailBuffer{data: nil, limit: bazelOutput}
	// Bazel sums up its tests on stdout.
	cmd.Stdout, cmd.Stderr = errs, errs

	err := cmd.Run()
	out := libraryRun{
		name: plan.Library, outcome: notChecked, statuses: nil, why: nil, tests: nil,
	}

	var exit *exec.ExitError

	tests := openTests(plan, err, errs.data)

	switch {
	case err == nil:
		out.outcome, out.statuses = held, recheck.BazelStatuses(plan)
	case limited.Err() != nil:
		out.why = fmt.Errorf("%w of %s", errTimeLimit, limit)
	case len(tests) > 0:
		out.outcome, out.statuses, out.tests = held, recheck.BazelStatuses(plan), tests
	case killedBySignal(err):
		out.why = errKilled
	case errors.As(err, &exit) && recheck.BazelRefused(exit.ExitCode(), string(errs.data)):
		out.outcome = refused
	case bytes.Contains(errs.data, []byte(localclaims.CannotFindCC)):
		out.why = errNoCompiler
	default:
		r.sayFull(filepath.Dir(home))

		out.why = fmt.Errorf("%w: %w: %s", errBazelFailed, err, lastSaid(errs.data))
	}

	return out
}

func openTests(plan *claims.Plan, err error, output []byte) []string {
	exit, ok := errors.AsType[*exec.ExitError](err)
	if !ok || recheck.BazelVerb(plan) != cmdTest {
		return nil
	}

	return localclaims.TestsFailed(exit.ExitCode(), string(output))
}

// lastSaid is the end of Bazel's output in whole lines, the first error in it on top: a report
// shows only the first line of a reason.
func lastSaid(output []byte) []byte {
	start := max(0, len(output)-stderrTail)
	if start > 0 && output[start-1] != '\n' {
		if next := bytes.IndexByte(output[start:], '\n'); next >= 0 {
			start += next + 1
		}
	}

	said := output[start:]
	for line := range bytes.Lines(said) {
		if bytes.HasPrefix(line, []byte("error:")) || bytes.HasPrefix(line, []byte("ERROR:")) {
			if bytes.HasPrefix(said, line) {
				break
			}

			return slices.Concat(line, said)
		}
	}

	return said
}

func (r *bazelRunner) announce(ctx context.Context, room string) {
	free, known := r.freeIn(room)
	if known && free < buildNeeds && r.warn != nil {
		r.warn.Printf(
			"Warning: %s has %.1f GB free and the build needs about 10 GB. "+
				"Set TMPDIR to a folder with more room. Trying anyway.",
			room, float64(free)/gigabyte,
		)
	}

	if r.out != nil && !isQuiet(ctx) {
		say.Printf(r.out,
			"Bazel now builds the Rattle standard library and the proofs. That usually takes "+
				"about 10 minutes and needs about 10 GB of disk and 10 GB of memory.\n")
	}
}

func (r *bazelRunner) sayFull(room string) {
	free, known := r.freeIn(room)
	if known && free < diskNearly && r.warn != nil {
		r.warn.Printf(
			"The disk was full: %s ran out of space. Set TMPDIR to a folder with about 10 GB free.",
			room,
		)
	}
}

// showElapsed counts up on a terminal until the returned function is called.
func (r *bazelRunner) showElapsed() func() { return showElapsed(r.ticks, r.tick) }

func showElapsed(out io.Writer, tick time.Duration) func() {
	if out == nil {
		return func() {}
	}

	stop, ended := make(chan struct{}), make(chan struct{})
	start := time.Now()

	go func() {
		defer close(ended)

		ticker := time.NewTicker(cmp.Or(tick, buildTick))
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				say.Printf(out, "\r\x1b[2KBuilding, %s so far",
					time.Since(start).Round(time.Second))
			case <-stop:
				say.Printf(out, "\r\x1b[2K")

				return
			}
		}
	}()

	return func() {
		close(stop)
		<-ended
	}
}

// The release's workspace needs a user.bazelrc, which a checker leaves empty.
func (r *bazelRunner) prepare(dir string) error {
	files := map[string][]byte{
		filepath.Join(dir, "MODULE.bazel"): recheck.BazelModule(r.rattle),
		filepath.Join(dir, ".bazelrc"):     recheck.BazelRC(r.cache),
	}

	user := filepath.Join(r.rattle, "user.bazelrc")

	_, err := os.Stat(user)
	if errors.Is(err, fs.ErrNotExist) {
		files[user] = nil
	}

	unsteer(dir)

	for path, data := range files {
		err = os.WriteFile(path, data, ownerFile)
		if err != nil {
			return fmt.Errorf("write the bazel files: %w", err)
		}
	}

	return nil
}

// Bazel leaves its output folders read-only, which stops a plain removal.
func removeAll(dir string) {
	open := func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			_ = os.Chmod(path, ownerDir) //nolint:errcheck,gosec // our own temporary folder
		}

		return nil
	}

	_ = filepath.WalkDir(dir, open) //nolint:errcheck // best effort

	_ = os.RemoveAll(dir) //nolint:errcheck // a leftover temporary folder is harmless
}
