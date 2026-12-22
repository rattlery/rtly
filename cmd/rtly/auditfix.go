package main

import (
	"context"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/say"
)

const flagFix = "--fix"

// fixAll suggests or applies a clean version per affected package and returns how many it fixed.
func fixAll(
	ctx context.Context, deps env, client *fetch.Client, found []fetch.Finding, apply bool,
) (int, error) {
	ranges, err := projectRanges()
	if err != nil {
		return 0, err
	}

	fixed := 0

	for _, item := range found {
		if len(item.Problems) == 0 {
			continue
		}

		version, affected, err := client.FixFor(ctx, item.Name, item.Version, ranges[item.Name])
		if err != nil {
			return fixed, err //nolint:wrapcheck // worded by fetch
		}

		switch {
		case !affected:
		case version == "":
			say.Printf(deps.stdout, "%s: no newer version without this problem.\n", item.Name)
		case !apply:
			say.Printf(
				deps.stdout,
				"%s: %s is free of it. rtly audit --fix takes it.\n",
				item.Name,
				version,
			)
		default:
			fixed += applyFix(ctx, deps, client, item, version)
		}
	}

	return fixed, nil
}

func applyFix(
	ctx context.Context, deps env, client *fetch.Client, item fetch.Finding, version string,
) int {
	_, err := client.AddTree(ctx, ".", item.Name+"@"+version, false)
	if err != nil {
		say.Printf(deps.stdout, "Warning: %s stays at %s: %s\n", item.Name, item.Version, err)

		return 0
	}

	say.Printf(deps.stdout, "Updated %s %s to %s\n", item.Name, item.Version, version)
	deps.add(updatedKey, map[string]any{"name": item.Name, "from": item.Version, "to": version})

	return 1
}
