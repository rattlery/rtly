// Package mcp serves the rtly tools over the Model Context Protocol.
package mcp

import (
	"context"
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

func newTool(name, description string) *sdk.Tool {
	return &sdk.Tool{
		Name:         name,
		Description:  description,
		Meta:         nil,
		Annotations:  nil,
		InputSchema:  nil,
		OutputSchema: nil,
		Title:        "",
		Icons:        nil,
	}
}

// New builds the MCP server with every tool registered.
const addAbout = "Add a package (github.com/owner/name, with or without @version) to the project in dir."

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

	sdk.AddTool(
		srv,
		newTool("search", "Search Rattlery packages. Set proved to list only fully proved ones."),
		s.search,
	)
	sdk.AddTool(srv, newTool(
		"inspect",
		"Show a package or one version: versions, tier and claims. Claims are as claimed by the publisher. "+
			"Several libraries or over 200 properties give a count per library: set library to list one, 200 a page. "+
			"Properties that cover nothing are under the library (none).",
	), s.inspect)
	sdk.AddTool(srv, newTool("add", addAbout), s.add)
	sdk.AddTool(srv, newTool("remove", "Remove a package from the project in dir."), s.remove)
	sdk.AddTool(
		srv,
		newTool("update", "Move one package, or every one, in dir to its newest version."),
		s.update,
	)
	sdk.AddTool(
		srv,
		newTool("outdated", "List packages in dir that have a newer version."),
		s.outdated,
	)
	sdk.AddTool(
		srv,
		newTool("diff", "Show the contract and claim changes between two versions of a package."),
		s.diff,
	)
	sdk.AddTool(
		srv,
		newTool("audit", "Check the lockfile in dir for yanks, deprecations and advisories."),
		s.audit,
	)
	sdk.AddTool(
		srv,
		newTool("verify", "Re-verify every package in the lockfile of the project in dir."),
		s.verify,
	)
	sdk.AddTool(srv, newTool("doctor", "Check this machine for publishing and fetching."), s.doctor)
	s.addPublishing(srv)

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

func (s *Server) hub() string {
	if s.Hub != "" {
		return s.Hub
	}

	if env := os.Getenv("RTLY_HUB"); env != "" {
		return env
	}

	return defaultHub
}
