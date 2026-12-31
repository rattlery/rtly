// Command mcpregistry writes the MCP Registry entries for a published rtly release.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/release"
	"github.com/rattlery/rtly/internal/root"
)

const (
	source   = "rattlery/rtly"
	schema   = "https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json"
	website  = "https://rattlery.dev/agents#mcp"
	fileMode = 0o600
)

var (
	errUsage    = errors.New("usage: mcpregistry <vX.Y.Z> <folder>")
	errUnlisted = errors.New("not in the signed checksums")
)

type runner func(ctx context.Context, args ...string) ([]byte, error)

type entry struct {
	Schema      string      `json:"$schema"`
	Name        string      `json:"name"`
	Title       string      `json:"title"`
	Description string      `json:"description"`
	Version     string      `json:"version"`
	WebsiteURL  string      `json:"websiteUrl"`
	Icons       []icon      `json:"icons"`
	Repository  *repository `json:"repository,omitempty"`
	Remotes     []transport `json:"remotes,omitempty"`
	Packages    []bundle    `json:"packages,omitempty"`
}

type icon struct {
	Src      string   `json:"src"`
	MimeType string   `json:"mimeType"`
	Sizes    []string `json:"sizes"`
}

type repository struct {
	URL    string `json:"url"`
	Source string `json:"source"`
}

type transport struct {
	Type string `json:"type"`
	URL  string `json:"url,omitempty"`
}

type bundle struct {
	RegistryType string    `json:"registryType"`
	Identifier   string    `json:"identifier"`
	FileSHA256   string    `json:"fileSha256"`
	Transport    transport `json:"transport"`
}

func main() {
	key, err := root.Builtin()
	if err == nil {
		err = write(context.Background(), os.Args[1:], gh, []hybrid.PublicKey{key}, os.Stdout)
	}

	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "mcpregistry:", err)

		os.Exit(1)
	}
}

func gh(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "gh", args...) //nolint:gosec // fixed program, checked tag
	cmd.Stderr = os.Stderr

	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh %s %s: %w", args[0], args[1], err)
	}

	return out, nil
}

func write(
	ctx context.Context,
	args []string,
	run runner,
	keys []hybrid.PublicKey,
	log io.Writer,
) error {
	if len(args) != 2 || !release.ValidEntry("rtly", args[0]) {
		return errUsage
	}

	tag, folder := args[0], args[1]

	sums, err := signedSums(ctx, tag, run, keys)
	if err != nil {
		return err
	}

	local, err := localEntry(tag, sums)
	if err != nil {
		return err
	}

	entries := []entry{hostedEntry(), local}

	for i, name := range []string{"hosted.json", "rtly.json"} {
		body, err := json.MarshalIndent(&entries[i], "", "  ")
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}

		path := filepath.Join(folder, name)

		err = os.WriteFile(path, append(body, '\n'), fileMode) //nolint:gosec // the caller's folder
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}

		_, err = fmt.Fprintf(log, "%s\n%s\n", path, body)
		if err != nil {
			return fmt.Errorf("print %s: %w", name, err)
		}
	}

	return nil
}

func signedSums(
	ctx context.Context,
	tag string,
	run runner,
	keys []hybrid.PublicKey,
) (release.Sums, error) {
	assets := map[string][]byte{}

	for _, name := range []string{"checksums.txt", "checksums.txt.sig"} {
		data, err := run(ctx, "release", "download", tag,
			"--repo", source, "--pattern", name, "--output", "-")
		if err != nil {
			return nil, err
		}

		assets[name] = data
	}

	sums, err := release.Verify(keys, tag, assets["checksums.txt"], assets["checksums.txt.sig"])
	if err != nil {
		return nil, fmt.Errorf("the signature of %s: %w", tag, err)
	}

	return sums, nil
}

func logo() []icon {
	return []icon{{
		Src:      "https://rattlery.dev/static/logo.svg",
		MimeType: "image/svg+xml",
		Sizes:    []string{"any"},
	}}
}

// The registry never lets a published version change: an edit here needs a new version number.
func hostedEntry() entry {
	return entry{
		Schema: schema,
		Name:   "dev.rattlery/registry",
		Title:  "Rattlery: Rattle Package Registry",
		Description: "Search packages for Rattle, Anthropic's proved programming language. " +
			"Read contracts and readmes.",
		Version:    "1.0.0",
		WebsiteURL: website,
		Icons:      logo(),
		Repository: nil,
		Remotes:    []transport{{Type: "streamable-http", URL: "https://api.rattlery.dev/mcp"}},
		Packages:   nil,
	}
}

func localEntry(tag string, sums release.Sums) (entry, error) {
	platforms := []string{
		"linux_amd64",
		"linux_arm64",
		"darwin_arm64",
		"darwin_amd64",
		"windows_amd64",
		"windows_arm64",
	}
	packages := make([]bundle, 0, len(platforms))

	for _, platform := range platforms {
		file := "rtly_" + platform + ".mcpb"

		hash, listed := sums[file]
		if !listed {
			return entry{}, fmt.Errorf("%s: %w", file, errUnlisted)
		}

		packages = append(packages, bundle{
			RegistryType: "mcpb",
			Identifier:   "https://github.com/" + source + "/releases/download/" + tag + "/" + file,
			FileSHA256:   hash,
			Transport:    transport{Type: "stdio", URL: ""},
		})
	}

	return entry{
		Schema: schema,
		Name:   "dev.rattlery/rtly",
		Title:  "rtly: Rattle Package Manager",
		Description: "The package manager for Rattle, like pip, uv or cargo: " +
			"search, add, update, verify and publish.",
		Version:    strings.TrimPrefix(tag, "v"),
		WebsiteURL: website,
		Icons:      logo(),
		Repository: &repository{URL: "https://github.com/" + source, Source: "github"},
		Remotes:    nil,
		Packages:   packages,
	}, nil
}
