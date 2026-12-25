package main

import (
	"context"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

func warnOffLog(ctx context.Context, deps env) int {
	file, err := lock.Read(".")
	if err != nil {
		return 0
	}

	client, err := newFetch(deps)
	if err != nil {
		return 0
	}

	client.Reuse = true

	rows := offRows(ctx, client, file)
	for _, row := range rows {
		say.Printf(deps.stdout, "Warning: %s.\n", fetch.OffLogText(&row))
	}

	return len(rows)
}

func offRows(ctx context.Context, client *fetch.Client, file lock.File) []lock.Package {
	var out []lock.Package

	for _, row := range file.Packages {
		if _, off := client.OffLog(ctx, ".", &row); off {
			out = append(out, row)
		}
	}

	return out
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
	rows := offRows(ctx, client, file)

	for _, row := range rows {
		version := rightVersion(ctx, client, file, &row)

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
