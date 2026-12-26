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

const (
	flagJSON = "--json"

	initAbout = "" +
		"Write or update rattlery.json, the publishing manifest, for the project in dir. " +
		"What you leave out is kept from the old file or read from the project. Use it " +
		"before claims and publish."
	claimsAbout = "" +
		"Build and prove the project in dir and return what publish would claim, as JSON. It " +
		"can take minutes and needs x86-64 Linux. It uploads nothing."
	publishAbout = "" +
		"Publish the package in dir. Publishing is public and permanent: a version can never " +
		"be replaced or deleted. Without confirm this is a dry run that uploads nothing. Ask " +
		"the user first, then pass confirm with the exact name@version from the dry run to " +
		"upload. With all, confirm holds every name@version the dry run says to publish, " +
		"separated by commas. Upload needs a saved login or CI."
)

var errConfirm = errors.New("nothing was uploaded: confirm does not match")

type initIn struct {
	Dir         string `json:"dir,omitempty"         jsonschema:"project folder. Leave out for the current one"`
	Name        string `json:"name,omitempty"        jsonschema:"full package name, such as github.com/owner/name"`
	Version     string `json:"version,omitempty"     jsonschema:"package version, such as 0.1.0"`
	Description string `json:"description,omitempty" jsonschema:"one line about the package"`
	License     string `json:"license,omitempty"     jsonschema:"SPDX licence id"`
	Keywords    string `json:"keywords,omitempty"    jsonschema:"up to 5 topic words, comma separated"`
	Toolchain   string `json:"toolchain,omitempty"   jsonschema:"hash of the Rattle toolchain"`
	CI          bool   `json:"ci,omitempty"          jsonschema:"also write the publishing workflow for GitHub or GitLab"`
	//nolint:lll,tagliatelle // the argument name assistants send
	UpdateCI bool `json:"update_ci,omitempty" jsonschema:"also replace version pins in the workflow that you or a bot changed"`
}

type publishIn struct {
	Dir string `json:"dir,omitempty" jsonschema:"project folder. Leave out for the current one"`
	//nolint:lll // one tag
	Confirm string `json:"confirm,omitempty" jsonschema:"name@version from the dry run, to upload. Leave empty for a dry run"`
	All     bool   `json:"all,omitempty"     jsonschema:"every package of the repository, dependencies first"`
}

func (s *Server) addPublishing(srv *sdk.Server) {
	sdk.AddTool(
		srv,
		destroys("init", "Write the publishing manifest", initAbout),
		s.initProject,
	)
	sdk.AddTool(srv, writes(
		"claims",
		"Run the proofs of this project",
		claimsAbout,
	), s.claims)
	sdk.AddTool(srv, destroys("publish", "Publish a package", publishAbout), s.publish)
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
		{"--keywords", input.Keywords},
		{"--toolchain", input.Toolchain},
	} {
		if field[1] != "" {
			args = append(args, field[0], field[1])
		}
	}

	switch {
	case input.UpdateCI:
		args = append(args, "--update-ci")
	case input.CI:
		args = append(args, "--ci")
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
