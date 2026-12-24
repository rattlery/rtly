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

func newTool(name, description string, readOnly bool) *sdk.Tool {
	return &sdk.Tool{
		Name:        name,
		Description: description,
		Meta:        nil,
		Annotations: &sdk.ToolAnnotations{
			ReadOnlyHint:    readOnly,
			DestructiveHint: nil,
			IdempotentHint:  false,
			OpenWorldHint:   nil,
			Title:           "",
		},
		InputSchema:  nil,
		OutputSchema: nil,
		Title:        "",
		Icons:        nil,
	}
}

func reads(name, description string) *sdk.Tool { return newTool(name, description, true) }

func writes(name, description string) *sdk.Tool { return newTool(name, description, false) }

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

// New builds the MCP server with every tool registered.
func (s *Server) New() *sdk.Server {
	version := s.Version
	if version == "" {
		version = "dev"
	}

	info := &sdk.Implementation{
		Name:        "rtly",
		Version:     version,
		Title:       "",
		Description: "",
		WebsiteURL:  "",
		Icons:       nil,
	}
	srv := sdk.NewServer(info, nil)
	srv.AddReceivingMiddleware(oldArguments)

	sdk.AddTool(
		srv,
		reads("search", "Search Rattlery, the Rattle package hub, for packages or functions."),
		s.search,
	)
	sdk.AddTool(srv, reads("info", infoAbout), s.inspect)
	sdk.AddTool(
		srv,
		writes("add", "Add packages, each with or without @version, to the project in dir."),
		s.add,
	)
	sdk.AddTool(srv, writes("remove", "Remove a package from the project in dir."), s.remove)
	sdk.AddTool(
		srv,
		writes("update", "Move one package, or every one, in dir to its newest version."),
		s.update,
	)
	s.addProjectTools(srv)
	sdk.AddTool(srv, reads("doctor", "Check that this machine can fetch and publish."), s.doctor)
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
	sdk.AddTool(srv, writes("fetch", "Install the versions in rtly.lock."), s.inProject("fetch"))
	sdk.AddTool(srv, writes("lock", "Rewrite rtly.lock to match rtly.toml."), s.inProject("lock"))
	sdk.AddTool(
		srv,
		reads("list", "List the locked packages with version and licence."),
		s.inProject("list"),
	)
	sdk.AddTool(
		srv,
		reads("tree", "Show the dependency tree of the project in dir."),
		s.inProject("tree"),
	)
	sdk.AddTool(srv, reads("why", "Show which dependencies bring in a locked package."), s.why)
	sdk.AddTool(srv, reads("outdated", "List locked packages, or one, that have a newer version."),
		s.onLocked("outdated"))
	sdk.AddTool(
		srv,
		reads("diff", "Show the contract and claim changes between two versions of a package."),
		s.diff,
	)
	sdk.AddTool(
		srv,
		reads("audit", "Check locked packages, or one, for yanks, deprecations and advisories."),
		s.onLocked("audit"),
	)
	sdk.AddTool(
		srv,
		writes("verify", "Re-verify every package in rtly.lock."),
		s.inProject("verify"),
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
