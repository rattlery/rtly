package main

import (
	"context"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/say"
)

const flagFix = "--fix"

func noteFixed(row map[string]any, version string) {
	if version != "" {
		row["fixed"] = version
	}
}

func fixAll(
	ctx context.Context, deps env, client *fetch.Client, found []fetch.Finding,
	rows []map[string]any, apply bool,
) (int, error) {
	ranges, err := projectRanges()
	if err != nil {
		return 0, err
	}

	fixed := 0

	for index, item := range found {
		if len(item.Problems) == 0 {
			continue
		}

		version, affected, err := client.FixFor(ctx, item.Name, item.Version, ranges[item.Name])
		if err != nil {
			return fixed, err //nolint:wrapcheck // worded by fetch
		}

		noteFixed(rows[index], version)

		switch {
		case !affected:
		case version == "":
			noteFixed(rows[index], sayNoFix(ctx, deps, client, &item, ranges[item.Name]))
		case !apply:
			sayFix(deps, &item, version)
		default:
			fixed += applyFix(ctx, deps, client, &item, version, ranges[item.Name])
		}
	}

	return fixed, nil
}

func sayFix(deps env, item *fetch.Finding, version string) {
	if item.Deprecated {
		say.Printf(
			deps.stdout,
			"%s: rtly audit --fix takes %s. The deprecation covers that version too.\n",
			item.Name,
			version,
		)

		return
	}

	say.Printf(
		deps.stdout,
		"%s: %s is free of it. rtly audit --fix takes it.\n",
		item.Name,
		version,
	)
}

func sayNoFix(
	ctx context.Context, deps env, client *fetch.Client, item *fetch.Finding, rng string,
) string {
	if rng != "" {
		version, _, err := client.FixFor(ctx, item.Name, item.Version, "")
		if err == nil && version != "" {
			sayOutsideRange(deps, item, version, rng)

			return version
		}
	}

	say.Printf(deps.stdout, "%s: no newer version without this problem.\n", item.Name)

	return ""
}

func sayOutsideRange(deps env, item *fetch.Finding, version, rng string) {
	if item.Deprecated {
		say.Printf(
			deps.stdout,
			"%s: rtly.toml asks for %s. rtly update --latest %s takes %s. "+
				"The deprecation covers that version too.\n",
			item.Name,
			rng,
			item.Name,
			version,
		)

		return
	}

	say.Printf(
		deps.stdout,
		"%s: %s is free of it, but rtly.toml asks for %s. rtly update --latest %s takes it.\n",
		item.Name,
		version,
		rng,
		item.Name,
	)
}

func applyFix(
	ctx context.Context, deps env, client *fetch.Client, item *fetch.Finding, version, rng string,
) int {
	work, _, err := applyVersion(ctx, deps, client, item.Name, version, rng)
	if err != nil {
		say.Printf(deps.stdout, "Warning: %s stays at %s: %s\n", item.Name, item.Version, err)

		return 0
	}

	old, _ := work.before.Find(item.Name)
	row, _ := work.after.Find(item.Name)

	sayUpdated(deps, &old, row.Version, changesIn(ctx, client, &old, row.Version), applyUpdate)
	work.report(ctx, deps, client, item.Name)

	return 1
}
