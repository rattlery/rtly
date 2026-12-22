package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/say"
)

type searchHit struct {
	Owner       string `json:"owner"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Latest      string `json:"latest"`
	Tier        string `json:"tier"`
	standing
}

type searchReply struct {
	Packages []searchHit `json:"packages"`
	Total    int         `json:"total"`
}

func searchCmd(ctx context.Context, deps env, args []string) error {
	asJSON := slices.Contains(args, flagJSON)
	query := strings.Join(
		slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == flagJSON }),
		" ",
	)

	for _, arg := range args {
		if arg != flagJSON && strings.HasPrefix(arg, "-") {
			return usageError("unknown flag " + arg + ". Usage: rtly search <words> [--json]")
		}
	}

	if query == "" {
		return usageError("search needs a word to search for. Usage: rtly search <words> [--json]")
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

	for _, pkg := range reply.Packages {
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
	var wait sync.WaitGroup

	for i := range hits {
		wait.Go(func() {
			hit := &hits[i]
			doc, err := readPackage(ctx, client, hit.Owner+"/"+hit.Name)
			ver := doc.version(hit.Latest)

			if err != nil || ver.Tier == "" {
				hit.standing = standingOf(hit.Tier, "", nil)

				return
			}

			hit.standing = standingOf(ver.Tier, ver.Via, ver.Recheck)
		})
	}

	wait.Wait()
}
