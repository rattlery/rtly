package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/say"
	"golang.org/x/sync/errgroup"
)

const searchReads = 4

type searchHit struct {
	standing

	Owner       string `json:"owner"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Latest      string `json:"latest"`
	Tier        string `json:"tier"`
}

type searchReply struct {
	Packages []searchHit `json:"packages"`
	Total    int         `json:"total"`
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func searchQuery(args []string) (string, bool, error) {
	asJSON := slices.Contains(args, flagJSON)
	query := strings.Join(
		slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == flagJSON }),
		" ",
	)

	for _, arg := range args {
		if arg != flagJSON && strings.HasPrefix(arg, "-") {
			return "", false, usageError(
				"unknown flag " + arg + ". Usage: rtly search <words> [--json]",
			)
		}
	}

	if query == "" {
		return "", false, usageError(
			"search needs a word to search for. Usage: rtly search <words> [--json]",
		)
	}

	return query, asJSON, nil
}

func searchCmd(ctx context.Context, deps env, args []string) error {
	query, asJSON, err := searchQuery(args)
	if err != nil {
		return err
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	body, err := client.Search(ctx, query)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	var reply searchReply

	err = json.Unmarshal(body, &reply)
	if err != nil {
		return fmt.Errorf("%w: the hub sent a search reply rtly cannot read", fetch.ErrNetwork)
	}

	vouch(ctx, client, reply.Packages)

	if asJSON {
		return printJSON(deps.stdout, reply)
	}

	if len(reply.Packages) == 0 {
		say.Printf(deps.stdout, "No packages match %q.\n", query)

		return nil
	}

	for i := range reply.Packages {
		pkg := &reply.Packages[i]

		say.Printf(
			deps.stdout, "%s/%s  %s\n    %s\n    Proof: %s. Trust: %s. Re-check: %s.\n",
			pkg.Owner, pkg.Name, pkg.Latest, pkg.Description, pkg.Proof, pkg.Trust, pkg.Recheck,
		)
	}

	if reply.Total > len(reply.Packages) {
		say.Printf(deps.stdout, "Showing %d of %d matches.\n", len(reply.Packages), reply.Total)
	}

	return nil
}

func vouch(ctx context.Context, client *fetch.Client, hits []searchHit) {
	var group errgroup.Group

	group.SetLimit(searchReads)

	for i := range hits {
		group.Go(func() error {
			hit := &hits[i]
			doc, err := readPackage(ctx, client, hit.Owner+"/"+hit.Name)
			ver := doc.version(hit.Latest)

			tier, via, check := hit.Tier, "", (*hubRecheck)(nil)
			if err == nil && ver.Tier != "" {
				tier, via, check = ver.Tier, ver.Via, ver.Recheck
			}

			hit.standing = standingOf(tier, via, check)

			return nil
		})
	}

	_ = group.Wait() //nolint:errcheck // a failed read falls back to the search row
}
