package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/say"
)

type searchHit struct {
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

	if asJSON {
		return printJSON(deps.stdout, reply)
	}

	if len(reply.Packages) == 0 {
		say.Printf(deps.stdout, "No packages match %q.\n", query)

		return nil
	}

	for _, pkg := range reply.Packages {
		say.Printf(
			deps.stdout, "%s/%s  %s  %s\n    %s\n",
			pkg.Owner, pkg.Name, pkg.Latest, pkg.Tier, pkg.Description,
		)
	}

	if reply.Total > len(reply.Packages) {
		say.Printf(deps.stdout, "Showing %d of %d matches.\n", len(reply.Packages), reply.Total)
	}

	return nil
}
