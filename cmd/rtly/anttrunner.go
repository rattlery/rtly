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
	"time"

	"github.com/rattlery/core/recheck"
)

const (
	anttWallClock = time.Hour
	anttWaitDelay = 5 * time.Second
	stderrTail    = 4 << 10
)

var (
	errReportTooLong = errors.New("antt wrote more than the report limit")
	errStopped       = errors.New("the run was stopped before it finished, so there is no verdict")
)

type anttRunner struct{ path string }

type tailBuffer struct {
	data  []byte
	limit int
}

func (t *tailBuffer) Write(chunk []byte) (int, error) {
	t.data = append(t.data, chunk...)
	t.data = t.tail(t.limit)

	return len(chunk), nil
}

func (t *tailBuffer) tail(size int) []byte { return t.data[max(0, len(t.data)-size):] }

func (r anttRunner) prove(ctx context.Context, dir string) ([]libraryRun, error) {
	statuses, err := r.run(ctx, dir)

	switch {
	case ctx.Err() != nil:
		return nil, errStopped
	case err != nil:
		return nil, err
	default:
		return []libraryRun{
			{name: "", outcome: held, statuses: statuses, why: nil, tests: nil},
		}, nil
	}
}

func cutShort(limited context.Context, ended error) error {
	switch {
	case limited.Err() != nil:
		return fmt.Errorf("%w of %s", errTimeLimit, anttWallClock)
	case killedBySignal(ended):
		return errKilled
	default:
		return nil
	}
}

func (r anttRunner) run(ctx context.Context, dir string) ([]recheck.Status, error) {
	home, err := os.MkdirTemp("", "rtly-antt-home-")
	if err != nil {
		return nil, fmt.Errorf("make the antt cache folder: %w", err)
	}

	defer os.RemoveAll(home) //nolint:errcheck // a leftover temporary folder is harmless

	raiseLimits()

	ctx, cancel := context.WithTimeout(ctx, anttWallClock)
	defer cancel()

	argv := recheck.Command(filepath.Base(dir))
	cmd := exec.CommandContext(ctx, r.path, argv[1:]...) //nolint:gosec // path from LookPath
	cmd.Dir = filepath.Dir(dir)
	cmd.Env = recheck.Env(home)
	cmd.WaitDelay = anttWaitDelay
	ownGroup(cmd)

	errs := &tailBuffer{data: nil, limit: stderrTail}
	cmd.Stderr = errs

	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("antt: %w", err)
	}

	err = cmd.Start()
	if err != nil {
		return nil, fmt.Errorf("start antt: %w", err)
	}

	out, readErr := io.ReadAll(io.LimitReader(pipe, recheck.MaxReport+1))
	if len(out) > recheck.MaxReport {
		cancel()

		_ = cmd.Wait() //nolint:errcheck // the report is refused either way

		return nil, errReportTooLong
	}

	waitErr := cmd.Wait()

	err = cutShort(ctx, waitErr)
	if err != nil {
		return nil, err
	}

	if readErr != nil {
		return nil, fmt.Errorf("read the antt report: %w", readErr)
	}

	statuses, parseErr := recheck.ParseReport(out)
	if parseErr != nil {
		if waitErr != nil {
			return nil, fmt.Errorf("antt failed: %w: %s", waitErr, bytes.TrimSpace(errs.data))
		}

		return nil, fmt.Errorf("antt report: %w", parseErr)
	}

	return statuses, nil
}
