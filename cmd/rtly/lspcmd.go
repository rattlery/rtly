package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lsp"
	"github.com/rattlery/rtly/internal/say"
)

// Editor clients add these to the command they start.
const (
	flagStdio         = "--stdio"
	flagClientProcess = "--clientProcessId"
	lspArgs           = 2
)

func lspDoc() doc {
	return doc{
		name:     cmdLSP,
		args:     "[" + flagStdio + "] [" + flagClientProcess + "=<n>]",
		need:     "",
		summary:  "serve editors over the Language Server Protocol (stdio)",
		examples: []string{"rtly lsp"},
		exits:    []int{0, 1, 2},
		notes: "An editor starts it and talks to it over stdin and stdout, so there is nothing to " +
			"type. It answers for rtly.toml, rtly.lock, .rt and .antt files.",
		hub: false,
	}
}

func lspCmd(ctx context.Context, deps env, args []string) error {
	for index, arg := range args {
		number, numbered := strings.CutPrefix(arg, flagClientProcess+"=")
		_, numberErr := strconv.ParseUint(number, 10, 32)

		if arg != flagStdio && (!numbered || numberErr != nil) {
			return strayArgs(cmdLSP, args[index:])
		}
	}

	ctx, stop := context.WithCancel(ctx)
	defer stop()

	program, err := os.Executable()
	if err != nil {
		return fmt.Errorf("finding rtly itself: %w", err)
	}

	server := lsp.New(buildVersion(), lsp.Child{Program: program}, bazel.ProjectDir)

	lsp.Commands(server)
	lsp.ServeToml(server, projectClient(deps.client.Base))
	server.ServeRattle(ctx, projectClient(deps.client.Base))
	server.ServeFeatures()

	// The raw stream, since a message must arrive byte for byte.
	err = server.Serve(ctx, deps.stdin, say.Raw(deps.stdout))
	if err != nil {
		return fmt.Errorf("serving the editor: %w", err)
	}

	return nil
}

// projectClient gives the editor a client with the files mirror of the trusted project asked about,
// and for no folder one that no project had a say in.
func projectClient(hub string) lsp.Connect {
	return func(dir string) (*fetch.Client, error) {
		client, err := fetch.New(hub)
		if err != nil {
			return nil, err //nolint:wrapcheck // worded by fetch
		}

		client.MirrorURL = fetch.OwnMirror()
		if dir != "" {
			client.MirrorURL = fetch.MirrorURL(dir)
		}

		return client, nil
	}
}
