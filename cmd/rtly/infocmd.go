package main

import (
	"context"
	"encoding/json"
	"io"
	"slices"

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
	client, err := newFetch(deps)
	if err != nil {
		return err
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

	doubts, err := client.Doubts(ctx, res.Name, res.Version)
	if err != nil {
		say.Printf(
			deps.stdout,
			"Warning: could not check %s %s for a failed re-check.\n",
			res.Name,
			res.Version,
		)
	}

	for _, doubt := range doubts {
		say.Printf(deps.stdout, "Warning: %s %s is %s\n", res.Name, res.Version, doubt)
	}

	return nil
}
