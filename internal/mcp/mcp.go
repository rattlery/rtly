// Package mcp serves the rtly tools over the Model Context Protocol.
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const defaultHub = "https://api.rattlery.dev"

// Backend runs one rtly command in a project folder and returns its output and exit code.
type Backend interface {
	Run(ctx context.Context, dir string, args []string) (string, int)
}

// Server holds the hub address and the backend.
type Server struct {
	Backend Backend
	Hub     string
	Version string
}

func newTool(name, title, description string, readOnly bool, destructive *bool) *sdk.Tool {
	return &sdk.Tool{
		Name:        name,
		Description: description,
		Meta:        nil,
		Annotations: &sdk.ToolAnnotations{
			ReadOnlyHint:    readOnly,
			DestructiveHint: destructive,
			IdempotentHint:  false,
			OpenWorldHint:   nil,
			Title:           title,
		},
		InputSchema:  nil,
		OutputSchema: nil,
		Title:        title,
		Icons:        nil,
	}
}

func reads(name, title, description string) *sdk.Tool {
	return newTool(name, title, description, true, nil)
}

// writes is a tool that changes files and removes or replaces nothing.
func writes(name, title, description string) *sdk.Tool {
	return newTool(name, title, description, false, new(false))
}

// destroys is a tool that modifies or deletes what is there.
func destroys(name, title, description string) *sdk.Tool {
	return newTool(name, title, description, false, new(true))
}

func oldArguments(next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
		call, ok := req.(*sdk.CallToolRequest)
		if ok {
			if call.Params.Name == "inspect" {
				call.Params.Name = "info"
			}

			call.Params.Arguments = renamed(call.Params.Name, call.Params.Arguments)
		}

		return next(ctx, method, req)
	}
}

func listName(args map[string]any) {
	if _, given := args["names"]; !given {
		args["names"] = []any{args["name"]}
	}

	delete(args, "name")
}

func renamed(tool string, raw json.RawMessage) json.RawMessage {
	var args map[string]any

	err := json.Unmarshal(raw, &args)

	spec, old := args["spec"]
	one, single := args["name"]

	if err != nil || !old && (tool != cmdAdd || !single) {
		return raw
	}

	if old && (!single || one == "") {
		args["name"] = spec
	}

	delete(args, "spec")

	if tool == cmdAdd {
		listName(args)
	}

	out, err := json.Marshal(args)
	if err != nil {
		return raw
	}

	return out
}

const cmdAdd = "add"

const infoAbout = "Show a package or one version: versions, proof tier, coverage and claims. " +
	"claims_source says whether the publisher claimed them or Rattlery read them from source. " +
	"Several libraries or over 200 properties give a count per library: set library to list one, 200 a page. " +
	"Properties that cover nothing are under the library (none)."

const instructions = "Use rtly to find, read, add, update, check or publish packages for Rattle, " +
	"a proved programming language. Package results come from the Rattlery registry."

// New builds the MCP server with every tool registered.
func (s *Server) New() *sdk.Server { //nolint:funlen // one case per branch, read in one place
	version := s.Version
	if version == "" {
		version = "dev"
	}

	info := &sdk.Implementation{
		Name:        "rtly",
		Version:     version,
		Title:       "Rattlery",
		Description: "Package manager and registry for Rattle, a proved programming language.",
		WebsiteURL:  "https://rattlery.dev/agents",
		Icons: []sdk.Icon{{
			Source:   "https://rattlery.dev/static/logo.svg",
			MIMEType: "image/svg+xml",
			Sizes:    []string{"any"},
			Theme:    "",
		}},
	}

	var options sdk.ServerOptions

	options.Instructions = instructions

	srv := sdk.NewServer(info, &options)
	srv.AddReceivingMiddleware(oldArguments)

	sdk.AddTool(
		srv,
		reads(
			"search",
			"Search Rattle packages",
			"Search Rattlery, the Rattle package hub, for packages or functions.",
		),
		s.search,
	)
	sdk.AddTool(srv, reads("info", "Show a package", infoAbout), s.inspect)
	sdk.AddTool(
		srv,
		destroys(
			"add",
			"Add packages",
			"Add packages, each with or without @version, to the project in dir.",
		),
		s.add,
	)
	sdk.AddTool(
		srv,
		destroys("remove", "Remove a package", "Remove a package from the project in dir."),
		s.remove,
	)
	sdk.AddTool(
		srv,
		destroys(
			"update",
			"Update packages",
			"Move one package, or every one, in dir to its newest version.",
		),
		s.update,
	)
	s.addProjectTools(srv)
	sdk.AddTool(
		srv,
		reads("doctor", "Check this machine", "Check that this machine can fetch and publish."),
		s.doctor,
	)
	s.addPublishing(srv)
	s.addHosted(srv)

	return srv
}

// Serve runs the server on stdin and stdout until the client leaves.
func (s *Server) Serve(ctx context.Context) error {
	err := s.New().Run(ctx, &sdk.StdioTransport{MaxLineLength: 0})
	if err != nil {
		return fmt.Errorf("serve: %w", err)
	}

	return nil
}

func (s *Server) addProjectTools(srv *sdk.Server) {
	inProject := func(tool *sdk.Tool) {
		sdk.AddTool(srv, tool, s.inProject(tool.Name))
	}

	inProject(destroys("fetch", "Install locked packages", "Install the versions in rtly.lock."))
	inProject(destroys("lock", "Rewrite the lockfile", "Rewrite rtly.lock to match rtly.toml."))
	inProject(
		reads("list", "List locked packages", "List the locked packages with version and licence."),
	)
	inProject(reads(
		"tree",
		"Show the dependency tree",
		"Show the dependency tree of the project in dir.",
	))
	sdk.AddTool(
		srv,
		reads("why", "Explain a dependency", "Show which dependencies bring in a locked package."),
		s.why,
	)
	sdk.AddTool(
		srv,
		reads(
			"outdated",
			"List outdated packages",
			"List locked packages, or one, that have a newer version.",
		),
		s.onLocked("outdated"),
	)
	sdk.AddTool(
		srv,
		reads(
			"diff",
			"Compare two versions",
			"Show the contract and claim changes between two versions of a package.",
		),
		s.diff,
	)
	sdk.AddTool(
		srv,
		reads(
			"audit",
			"Check for advisories",
			"Check locked packages, or one, for yanks, deprecations and advisories.",
		),
		s.onLocked("audit"),
	)
	inProject(
		writes("verify", "Verify installed packages", "Re-verify every package in rtly.lock."),
	)
}

func (s *Server) hub() string {
	if s.Hub != "" {
		return s.Hub
	}

	if env := os.Getenv("RTLY_HUB"); env != "" {
		return env
	}

	return defaultHub
}
