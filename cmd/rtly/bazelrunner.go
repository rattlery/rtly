package main

import (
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
	"time"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/core/recheck"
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

var errTimeLimit = errors.New("the build passed the time limit")

type bazelRunner struct {
	out    io.Writer
	ticks  io.Writer
	warn   *log.Logger
	free   func(string) (uint64, bool)
	path   string
	rattle string
	cache  string
	tick   time.Duration
	limit  time.Duration
	opts   claims.Options
}

func (r *bazelRunner) Run(ctx context.Context, dir string) ([]recheck.Status, error) {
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
) ([]recheck.Status, error) {
	home, err := os.MkdirTemp("", "rtly-bazel-home-")
	if err != nil {
		return nil, fmt.Errorf("make the bazel output folder: %w", err)
	}

	defer removeAll(home)

	raiseLimits()
	r.announce(ctx)

	done := r.showElapsed()
	defer done()

	var (
		statuses []recheck.Status
		failed   buildErrors
	)

	// One build per library, as the hub does, so a refused proof does not hide the others.
	for idx := range plans {
		proved, err := r.buildLibrary(ctx, dir, home, &plans[idx])
		if errors.Is(err, errStopped) {
			return nil, err
		}

		if err != nil {
			failed = append(failed, libraryFailure{library: plans[idx].Library, err: err})
		}

		statuses = append(statuses, proved...)
	}

	if len(failed) > 0 {
		return statuses, failed
	}

	return statuses, nil
}

func (r *bazelRunner) buildLibrary(
	ctx context.Context, dir, home string, plan *claims.Plan,
) ([]recheck.Status, error) {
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
	cmd.Stderr = errs

	err := cmd.Run()

	var exit *exec.ExitError

	switch {
	case ctx.Err() != nil:
		return nil, errStopped
	case limited.Err() != nil && err != nil:
		return nil, fmt.Errorf("%w of %s", errTimeLimit, limit)
	case killedBySignal(err):
		return nil, errStopped
	case err == nil:
		return recheck.BazelStatuses(plan), nil
	case errors.As(err, &exit) && recheck.BazelRefused(exit.ExitCode(), string(errs.data)):
		return nil, nil
	default:
		r.sayFull()

		return nil, fmt.Errorf("%w: %w: %s", errBazelFailed, err, errs.tail(stderrTail))
	}
}

func (r *bazelRunner) freeTemp() (uint64, bool) {
	if r.free != nil {
		return r.free(os.TempDir())
	}

	return freeBytes(os.TempDir())
}

func (r *bazelRunner) announce(ctx context.Context) {
	free, known := r.freeTemp()
	if known && free < buildNeeds && r.warn != nil {
		r.warn.Printf(
			"Warning: %s has %.1f GB free and the build needs about 10 GB. "+
				"Set TMPDIR to a folder with more room. Trying anyway.",
			os.TempDir(), float64(free)/gigabyte,
		)
	}

	if r.out != nil && !isQuiet(ctx) {
		say.Printf(r.out,
			"Bazel now builds the Rattle standard library and the proofs. That usually takes "+
				"about 10 minutes and needs about 10 GB of disk and 10 GB of memory.\n")
	}
}

func (r *bazelRunner) sayFull() {
	free, known := r.freeTemp()
	if known && free < diskNearly && r.warn != nil {
		r.warn.Printf(
			"The disk was full: %s ran out of space. Set TMPDIR to a folder with about 10 GB free.",
			os.TempDir(),
		)
	}
}

// showElapsed counts up on a terminal until the returned function is called.
func (r *bazelRunner) showElapsed() func() {
	out := r.ticks
	if out == nil {
		return func() {}
	}

	stop, ended := make(chan struct{}), make(chan struct{})
	start := time.Now()

	go func() {
		defer close(ended)

		ticker := time.NewTicker(cmp.Or(r.tick, buildTick))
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
