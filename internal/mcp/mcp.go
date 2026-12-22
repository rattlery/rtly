// Package mcp serves the rtly tools over the Model Context Protocol.
package mcp

import (
	"context"
	"fmt"
	"io"
	"os"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const defaultHub = "https://api.rattlery.dev"

// Backend is what the add, verify and doctor tools call.
type Backend interface {
	Add(ctx context.Context, hubURL, dir, spec string) error
	VerifyAll(ctx context.Context, hubURL, dir string) error
	Doctor(ctx context.Context, w io.Writer) int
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
	sdk.AddTool(
		srv,
		newTool("add", "Add a package (owner/name or owner/name@version) to the project in dir."),
		s.add,
	)
	sdk.AddTool(
		srv,
		newTool("verify", "Re-verify every package in the lockfile of the project in dir."),
		s.verify,
	)
	sdk.AddTool(srv, newTool("doctor", "Check this machine for publishing and fetching."), s.doctor)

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
