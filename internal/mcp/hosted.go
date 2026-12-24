package mcp

import (
	"context"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/hub"
)

type readmeIn struct {
	pkgIn

	Version string `json:"version,omitempty" jsonschema:"one version, optional"`
}

type contractsIn struct {
	pkgIn

	Version string `json:"version,omitempty" jsonschema:"one version, optional"`
	Item    string `json:"item,omitempty"    jsonschema:"one function, type, module or library, optional"`
}

func (s *Server) addHosted(srv *sdk.Server) {
	sdk.AddTool(
		srv,
		reads(
			"contracts",
			"Show the public items of a package or one version with their requires and ensures "+
				"contracts. Set item to one function or module. A long reply lists the names only.",
		),
		s.contracts,
	)
	sdk.AddTool(
		srv,
		reads(
			"readme",
			"Show a package or one version: how to add it, its proof state and its README.",
		),
		s.readme,
	)
}

func (s *Server) contracts(
	ctx context.Context,
	_ *sdk.CallToolRequest,
	input contractsIn,
) (*sdk.CallToolResult, any, error) {
	return s.hosted(ctx, "contracts", input.pkgIn, map[string]any{
		"version": input.Version, "item": input.Item,
	})
}

func (s *Server) readme(
	ctx context.Context, _ *sdk.CallToolRequest, input readmeIn,
) (*sdk.CallToolResult, any, error) {
	return s.hosted(ctx, "readme", input.pkgIn, map[string]any{"version": input.Version})
}

// Ask calls one tool of the hub's own MCP server, which already words the answer.
func Ask(
	ctx context.Context, base, version, tool string, args map[string]any,
) (*sdk.CallToolResult, error) {
	ctx, cancel := context.WithTimeout(ctx, hubTimeout)
	defer cancel()

	client := sdk.NewClient(&sdk.Implementation{
		Name:        "rtly",
		Version:     version,
		Title:       "",
		Description: "",
		WebsiteURL:  "",
		Icons:       nil,
	}, nil)

	session, err := client.Connect(ctx, &sdk.StreamableClientTransport{
		Endpoint:             strings.TrimRight(base, "/") + "/mcp",
		HTTPClient:           agent.Client(nil),
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
		MaxEventSize:         0,
		OAuthHandler:         nil,
	}, nil)
	if err != nil {
		return nil, hub.Unreachable(base, err) //nolint:wrapcheck // worded by hub
	}

	defer func() { _ = session.Close() }() //nolint:errcheck // the answer is already read

	res, err := session.CallTool(ctx, &sdk.CallToolParams{
		Meta:           nil,
		Name:           tool,
		Arguments:      args,
		InputResponses: nil,
		RequestState:   "",
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", tool, err)
	}

	return res, nil
}

func (s *Server) hosted(
	ctx context.Context, tool string, pkg pkgIn, args map[string]any,
) (*sdk.CallToolResult, any, error) {
	if pkg.name() == "" {
		return failure(errNoSpec)
	}

	args["name"] = pkg.name()

	for key, value := range args {
		if value == "" {
			delete(args, key)
		}
	}

	res, err := Ask(ctx, s.hub(), s.Version, tool, args)
	if err != nil {
		return failure(err)
	}

	return res, nil, nil
}
