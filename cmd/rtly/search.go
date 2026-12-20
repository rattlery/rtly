package main

import (
	"context"
	"encoding/json"
	"fmt"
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
	query := strings.Join(args, " ")

	client, err := fetch.New(deps.client.Base)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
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
