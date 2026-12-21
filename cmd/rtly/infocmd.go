package main

import (
	"context"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/say"
)

func infoCmd(ctx context.Context, deps env, args []string) error {
	client, err := fetch.New(deps.client.Base)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	res, err := client.Info(ctx, ".", args[0])
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	say.Printf(
		deps.stdout,
		"%s@%s\nTier: %s\nPublisher: %s\n",
		res.Name,
		res.Version,
		res.Tier,
		res.Publisher,
	)

	return nil
}
