package main

import (
	"context"
	"encoding/json"
	"io"
	"slices"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/say"
)

const flagJSON = "--json"

type infoReply struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Tier      string `json:"tier"`
	Publisher string `json:"publisher"`
}

func printJSON(out io.Writer, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err //nolint:wrapcheck // a plain value always encodes
	}

	say.Printf(out, "%s\n", data)

	return nil
}

func infoCmd(ctx context.Context, deps env, args []string) error {
	client, err := fetch.New(deps.client.Base)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	asJSON := slices.Contains(args, flagJSON)
	args = slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == flagJSON })

	if len(args) != 1 {
		return usageError(
			"info takes one package. Usage: rtly info <owner/name[@version]> [--json]",
		)
	}

	res, err := client.Info(ctx, ".", args[0])
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	if asJSON {
		return printJSON(deps.stdout, infoReply{
			Name: res.Name, Version: res.Version, Tier: res.Tier, Publisher: res.Publisher,
		})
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
