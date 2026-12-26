package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rattlery/rtly/internal/login"
)

const flagJSON = "--json"

var errConfirm = errors.New("nothing was uploaded: confirm does not match")

type initIn struct {
	Dir         string   `json:"dir,omitempty"`
	Name        string   `json:"name,omitempty"`
	Version     string   `json:"version,omitempty"`
	Description string   `json:"description,omitempty"`
	License     string   `json:"license,omitempty"`
	Keywords    []string `json:"keywords,omitempty"`
	Toolchain   string   `json:"toolchain,omitempty"`
	CI          string   `json:"ci,omitempty"`
}

type publishIn struct {
	Dir     string `json:"dir,omitempty"`
	Confirm string `json:"confirm,omitempty"`
	All     bool   `json:"all,omitempty"`
}

func (s *Server) call(
	ctx context.Context,
	dir string,
	args ...string,
) (*sdk.CallToolResult, any, error) {
	if s.Backend == nil {
		return failure(errBackend)
	}

	out, code := s.Backend.Run(ctx, dirOrDot(dir), args)
	res := text(out)
	res.IsError = code != 0

	return res, nil, nil
}

func (s *Server) initProject(
	ctx context.Context,
	_ *sdk.CallToolRequest,
	input initIn, //nolint:gocritic // the SDK passes the input by value
) (*sdk.CallToolResult, any, error) {
	args := []string{"init"}

	for _, field := range [][2]string{
		{"--name", input.Name},
		{"--version", input.Version},
		{"--description", input.Description},
		{"--license", input.License},
		{"--keywords", strings.Join(input.Keywords, ",")},
		{"--toolchain", input.Toolchain},
	} {
		if field[1] != "" {
			args = append(args, field[0], field[1])
		}
	}

	switch input.CI {
	case "write":
		args = append(args, "--ci")
	case "update":
		args = append(args, "--update-ci")
	default:
	}

	return s.call(ctx, input.Dir, args...)
}

func (s *Server) claims(
	ctx context.Context, _ *sdk.CallToolRequest, input dirIn,
) (*sdk.CallToolResult, any, error) {
	return s.call(ctx, input.Dir, "claims", flagJSON)
}

func (s *Server) publish(
	ctx context.Context, _ *sdk.CallToolRequest, input publishIn,
) (*sdk.CallToolResult, any, error) {
	if s.Backend == nil {
		return failure(errBackend)
	}

	publish := []string{"publish"}
	if input.All {
		publish = append(publish, "--all")
	}

	out, code := s.Backend.Run(
		ctx,
		dirOrDot(input.Dir),
		slices.Concat(publish, []string{flagDryRun, flagJSON}),
	)

	want := wouldPublish(out)
	if input.Confirm == "" || want == "" {
		res := text(out)
		res.IsError = code != 0 || input.Confirm != ""

		return res, nil, nil
	}

	if sortedList(input.Confirm) != want {
		return failure(fmt.Errorf("%w %q. The dry run gave:\n%s", errConfirm, want, out))
	}

	// Without a saved login, publish would wait for a GitHub code nobody can see.
	if !login.InCI(os.Getenv) {
		who, failed := s.Backend.Run(ctx, dirOrDot(input.Dir), []string{"whoami"})
		if failed != 0 {
			res := text(who)
			res.IsError = true

			return res, nil, nil
		}
	}

	return s.call(ctx, input.Dir,
		slices.Concat(publish, []string{"--yes", "--confirm", input.Confirm, flagJSON})...)
}

type dryPackage struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Status  string `json:"status"`
}

// wouldPublish is every name@version a dry run says to publish, sorted and comma-separated.
func wouldPublish(reply string) string {
	var seen struct {
		dryPackage

		Packages []dryPackage `json:"packages"`
	}

	if json.Unmarshal([]byte(reply), &seen) != nil {
		return ""
	}

	// A single dry run names its one package at the top.
	if seen.Name != "" {
		seen.Status = "to publish"
		seen.Packages = []dryPackage{seen.dryPackage}
	}

	var specs []string

	for _, one := range seen.Packages {
		if one.Status == "to publish" && one.Name != "" {
			specs = append(specs, one.Name+"@"+one.Version)
		}
	}

	return sortedList(strings.Join(specs, ","))
}

func sortedList(list string) string {
	items := strings.Split(strings.ReplaceAll(list, " ", ""), ",")
	slices.Sort(items)

	return strings.Join(items, ",")
}
