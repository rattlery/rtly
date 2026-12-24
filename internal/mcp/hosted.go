package mcp

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/fetch"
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
	args := map[string]any{"version": input.Version, "item": input.Item}

	res, _, err := s.hosted(ctx, "contracts", input.pkgIn, args)
	if err != nil || input.Item == "" || !says(res, "Nothing is named that") {
		return res, nil, err
	}

	rest, found := s.withoutLibrary(ctx, input.name(), input.Version, input.Item)
	if !found {
		return res, nil, nil
	}

	args["item"] = rest

	return s.hosted(ctx, "contracts", input.pkgIn, args)
}

func (s *Server) withoutLibrary(ctx context.Context, spec, version, item string) (string, bool) {
	prefix, rest, _ := strings.Cut(item, "::")

	return rest, s.isLibrary(ctx, spec, version, prefix)
}

// ItemWithoutLibrary drops a library prefix from an item, which the hub's lookup does not take.
func ItemWithoutLibrary(ctx context.Context, base, spec, version, item string) (string, bool) {
	if !strings.Contains(item, "::") {
		return "", false
	}

	server := &Server{Backend: nil, Hub: base, Version: ""}

	return server.withoutLibrary(ctx, spec, version, item)
}

func says(res *sdk.CallToolResult, words string) bool {
	return slices.ContainsFunc(res.Content, func(content sdk.Content) bool {
		text, ok := content.(*sdk.TextContent)

		return ok && strings.Contains(text.Text, words)
	})
}

type pkgRow struct {
	entry map[string]any
	full  string
}

func (s *Server) row(ctx context.Context, spec, version string) (pkgRow, error) {
	full, pinned, _ := strings.Cut(spec, "@")

	owner, name, err := manifest.ParseName(fetch.FromAddress(full))
	if err != nil {
		return pkgRow{}, fmt.Errorf("%s: %w", spec, err)
	}

	doc, err := s.document(ctx, "/v0/packages/"+owner+"/"+name, cmp.Or(version, pinned))
	if err != nil {
		return pkgRow{}, err
	}

	root := object(doc)
	if versions, ok := array(root["versions"]); ok && len(versions) > 0 {
		root = object(versions[0])
	}

	return pkgRow{full: owner + "/" + name, entry: root}, nil
}

func (s *Server) isLibrary(ctx context.Context, spec, version, library string) bool {
	row, err := s.row(ctx, spec, version)
	if err != nil {
		return false
	}

	libraries, _ := array(row.entry["libraries"])

	return slices.ContainsFunc(
		libraries,
		func(each any) bool { return object(each)["name"] == library },
	)
}

func (s *Server) noteReadme(ctx context.Context, res *sdk.CallToolResult, spec, version string) {
	const said = "Trust tier: " + fetch.TierRechecked

	if !says(res, said) {
		return
	}

	row, err := s.row(ctx, spec, version)
	if err != nil {
		return
	}

	s.noteVersions(ctx, row.full, row.entry)

	note := str(row.entry["recheck_note"])
	if note == "" {
		return
	}

	noted := "Trust tier: " + str(row.entry["trust_tier"]) + ", " + note

	for _, content := range res.Content {
		if text, is := content.(*sdk.TextContent); is {
			text.Text = strings.Replace(text.Text, said, noted, 1)
		}
	}
}

func (s *Server) readme(
	ctx context.Context, _ *sdk.CallToolRequest, input readmeIn,
) (*sdk.CallToolResult, any, error) {
	res, _, err := s.hosted(ctx, "readme", input.pkgIn, map[string]any{"version": input.Version})
	if err == nil {
		s.noteReadme(ctx, res, input.name(), input.Version)
	}

	return res, nil, err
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
