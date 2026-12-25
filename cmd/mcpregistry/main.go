// Command mcpregistry writes the MCP Registry entry for a published rtly release. CI runs it.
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
	website  = "https://rattlery.dev/agents"
	fileMode = 0o600
)

var (
	errUsage    = errors.New("usage: mcpregistry <vX.Y.Z> <folder>")
	errUnlisted = errors.New("not in the signed checksums")
)

type runner func(ctx context.Context, args ...string) ([]byte, error)

type entry struct {
	Schema      string     `json:"$schema"`
	Name        string     `json:"name"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Version     string     `json:"version"`
	WebsiteURL  string     `json:"websiteUrl"`
	Repository  repository `json:"repository"`
	Packages    []bundle   `json:"packages"`
}

type repository struct {
	URL    string `json:"url"`
	Source string `json:"source"`
}

type transport struct {
	Type string `json:"type"`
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

	body, err := json.MarshalIndent(&local, "", "  ")
	if err != nil {
		return fmt.Errorf("rtly.json: %w", err)
	}

	path := filepath.Join(folder, "rtly.json")

	err = os.WriteFile(path, append(body, '\n'), fileMode) //nolint:gosec // CI's folder
	if err != nil {
		return fmt.Errorf("rtly.json: %w", err)
	}

	_, err = fmt.Fprintf(log, "%s\n%s\n", path, body)
	if err != nil {
		return fmt.Errorf("print rtly.json: %w", err)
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

func localEntry(tag string, sums release.Sums) (entry, error) {
	platforms := []string{"darwin_arm64", "linux_amd64", "linux_arm64", "windows_amd64"}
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
			Transport:    transport{Type: "stdio"},
		})
	}

	return entry{
		Schema: schema,
		Name:   "io.github.rattlery/rtly",
		Title:  "rtly",
		Description: "rtly, the Rattle package manager: search, add, update and verify packages " +
			"from Rattlery.",
		Version:    strings.TrimPrefix(tag, "v"),
		WebsiteURL: website,
		Repository: repository{URL: "https://github.com/" + source, Source: "github"},
		Packages:   packages,
	}, nil
}
