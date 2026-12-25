package main

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

const (
	// logWait is all the time a check of rtly.lock against the log may take.
	logWait  = 5 * time.Second
	logAsks  = 8
	notAsked = "Warning: the signed log was not asked, so rtly.lock was not checked against it.\n"
)

type logAnswer struct {
	err    error
	logged string
	row    lock.Package
	off    bool
}

// warnOffLog says which rows the log does not hold. It gives their number and if all were read.
func warnOffLog(ctx context.Context, deps env) (int, bool) {
	file, err := lock.Read(".")
	if err != nil {
		return 0, true
	}

	rows, asked := offRows(ctx, deps, file)
	for i := range rows {
		say.Printf(deps.stdout, "Warning: %s.\n", fetch.OffLogText(&rows[i].row))
	}

	if !asked {
		say.Printf(deps.stdout, notAsked)
	}

	return len(rows), asked
}

// offRows reads what it can from the cache and asks the log once, for the other rows together.
func offRows(ctx context.Context, deps env, file lock.File) ([]logAnswer, bool) {
	answers := make([]logAnswer, len(file.Packages))
	all := make([]*logAnswer, len(file.Packages))

	for i := range file.Packages {
		answers[i] = logAnswer{err: nil, logged: "", row: file.Packages[i], off: false}
		all[i] = &answers[i]
	}

	cache, err := logClient(deps)
	if err != nil {
		return nil, false
	}

	cache.Offline, cache.Warnings = true, io.Discard
	askRows(ctx, cache, all)

	if !agent.Offline() {
		askOnline(ctx, deps, all)
	}

	asked := true

	var off []logAnswer

	for i := range answers {
		asked = asked && answers[i].err == nil

		if answers[i].off {
			off = append(off, answers[i])
		}
	}

	return off, asked
}

// askOnline asks again for the rows that the cache did not find good, within logWait.
func askOnline(ctx context.Context, deps env, all []*logAnswer) {
	rest := slices.DeleteFunc(all, func(answer *logAnswer) bool {
		return answer.err == nil && !answer.off
	})
	if len(rest) == 0 {
		return
	}

	client, err := logClient(deps)
	if err != nil {
		return
	}

	timed, cancel := context.WithTimeout(ctx, logWait)
	defer cancel()

	askRows(timed, client, rest)
}

func logClient(deps env) (*fetch.Client, error) {
	client, err := newFetch(deps)
	if err != nil {
		return nil, err
	}

	client.Reuse = true
	// What a row's signature is noted for is said by the command that reads the package.
	client.Notes = io.Discard

	return client, nil
}

func askRows(ctx context.Context, client *fetch.Client, answers []*logAnswer) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()

	var all sync.WaitGroup

	slots := make(chan struct{}, logAsks)

	for _, answer := range answers {
		slots <- struct{}{}

		all.Go(func() {
			defer func() { <-slots }()

			answer.logged, answer.off, answer.err = client.AskLog(ctx, ".", &answer.row)
			if errors.Is(answer.err, fetch.ErrNetwork) {
				stop()
			}
		})
	}

	all.Wait()
}

func rightVersion(
	ctx context.Context,
	client *fetch.Client,
	file lock.File,
	row *lock.Package,
) string {
	logged, off := client.OffLog(ctx, ".", row)
	if !off {
		return row.Version
	}

	return inRanges(file, row, logged)
}

// inRanges keeps the version of the row when only that one is in the range of rtly.toml.
func inRanges(file lock.File, row *lock.Package, logged string) string {
	ranges, err := projectRanges()
	if err != nil {
		return logged
	}

	moved := *row
	moved.Version = logged

	if !inRange(file, ranges[row.Name], &moved) && inRange(file, ranges[row.Name], row) {
		return row.Version
	}

	return logged
}

func repairedLine(offBefore []lock.Package, same string) string {
	if len(offBefore) > 0 {
		return "Repaired rtly.lock."
	}

	return same
}

func sayNewVersions(deps env, offBefore []lock.Package, now lock.File) {
	for _, row := range offBefore {
		sayNewVersion(deps, &row, now)
	}
}

func sayNewVersion(deps env, old *lock.Package, now lock.File) {
	row, found := now.Find(old.Name)
	if !found || row.Version == old.Version {
		return
	}

	say.Printf(
		deps.stdout,
		"Warning: the version and sha256 in the rtly.lock row of %s@%s did not match the signed "+
			"log, so rtly.lock now has %s.\n",
		old.Name, old.Version, row.Version,
	)
}

func warnLockRows(ctx context.Context, deps env) {
	warnMissing(deps)
	warnOffLog(ctx, deps)
}

func warnMissing(deps env) {
	cfg, err := config.Load(".")
	if err != nil {
		return
	}

	file, err := lock.Read(".")
	if err != nil {
		return
	}

	for _, name := range cfg.Dependencies {
		if _, found := file.Find(name); !found {
			say.Printf(
				deps.stdout,
				"Warning: %s is in rtly.toml and not in rtly.lock: run rtly lock.\n",
				name,
			)
		}
	}
}

func repairOffLog(
	ctx context.Context,
	deps env,
	client *fetch.Client,
	file lock.File,
) (lock.File, []lock.Package, error) {
	off, asked := offRows(ctx, deps, file)
	if !asked {
		say.Printf(deps.stdout, notAsked)
	}

	rows := make([]lock.Package, 0, len(off))

	for i := range off {
		row := off[i].row
		rows = append(rows, row)
		version := inRanges(file, &row, off[i].logged)

		err := addTo(ctx, deps, client, row.Name+"@"+version)
		if err != nil {
			return file, nil, entryError(row.Name, version, err)
		}
	}

	current, err := lock.Read(".")
	if err != nil {
		return file, nil, fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	return current, rows, nil
}
