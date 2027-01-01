// Command mcpbundle packs a built rtly into an MCPB bundle. The release build runs it.
package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	site     = "https://rattlery.dev"
	repo     = "https://github.com/rattlery/rtly"
	execMode = 0o755
	fileMode = 0o644
	outMode  = 0o600
	dirMode  = 0o750
)

var errUsage = errors.New(
	"usage: mcpbundle -bin <rtly> -os <goos> -version <version> -license <file> -notices <file> -out <file.mcpb>",
)

type options struct {
	bin, goos, version, license, notices, out string
}

//nolint:tagliatelle // the MCPB manifest spec names these keys
type manifest struct {
	ManifestVersion string        `json:"manifest_version"`
	Name            string        `json:"name"`
	DisplayName     string        `json:"display_name"`
	Version         string        `json:"version"`
	Description     string        `json:"description"`
	Author          author        `json:"author"`
	Repository      repository    `json:"repository"`
	Homepage        string        `json:"homepage"`
	License         string        `json:"license"`
	PrivacyPolicies []string      `json:"privacy_policies"`
	Server          server        `json:"server"`
	Compatibility   compatibility `json:"compatibility"`
}

type author struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type repository struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

//nolint:tagliatelle // the MCPB manifest spec names these keys
type server struct {
	Type       string    `json:"type"`
	EntryPoint string    `json:"entry_point"`
	MCPConfig  mcpConfig `json:"mcp_config"`
}

type mcpConfig struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

type compatibility struct {
	Platforms []string `json:"platforms"`
}

func main() {
	err := run(os.Args[1:])
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "mcpbundle:", err)

		os.Exit(1)
	}
}

func run(args []string) error {
	var opts options

	flags := flag.NewFlagSet("mcpbundle", flag.ContinueOnError)
	flags.StringVar(&opts.bin, "bin", "", "built rtly program")
	flags.StringVar(&opts.goos, "os", "", "its GOOS")
	flags.StringVar(&opts.version, "version", "", "release version")
	flags.StringVar(&opts.license, "license", "LICENSE", "license file")
	flags.StringVar(&opts.notices, "notices", "", "third-party notices file")
	flags.StringVar(&opts.out, "out", "", "bundle to write")

	err := flags.Parse(args)
	if err != nil {
		return fmt.Errorf("flags: %w", err)
	}

	if opts.bin == "" || opts.goos == "" || opts.version == "" || opts.notices == "" ||
		opts.out == "" {
		return errUsage
	}

	data, err := bundle(&opts)
	if err != nil {
		return err
	}

	err = os.MkdirAll(filepath.Dir(opts.out), dirMode)
	if err != nil {
		return fmt.Errorf("output folder: %w", err)
	}

	err = os.WriteFile(opts.out, data, outMode)
	if err != nil {
		return fmt.Errorf("write bundle: %w", err)
	}

	return nil
}

func describe(goos, version, entry string) manifest {
	platform := goos
	if goos == "windows" {
		platform = "win32"
	}

	return manifest{
		ManifestVersion: "0.3",
		Name:            "rtly",
		DisplayName:     "rtly",
		Version:         version,
		Description:     "Search, inspect, add and verify Rattle packages on Rattlery.",
		Author:          author{Name: "Rattlery", URL: site},
		Repository:      repository{Type: "git", URL: repo},
		Homepage:        site,
		License:         "Apache-2.0",
		PrivacyPolicies: []string{site + "/privacy"},
		Server: server{
			Type:       "binary",
			EntryPoint: entry,
			MCPConfig:  mcpConfig{Command: "${__dirname}/" + entry, Args: []string{"mcp"}},
		},
		Compatibility: compatibility{Platforms: []string{platform}},
	}
}

func bundle(opts *options) ([]byte, error) {
	entry := "server/rtly"
	if opts.goos == "windows" {
		entry += ".exe"
	}

	about, err := json.MarshalIndent(describe(opts.goos, opts.version, entry), "", "  ")
	if err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}

	program, err := os.ReadFile(opts.bin)
	if err != nil {
		return nil, fmt.Errorf("read rtly: %w", err)
	}

	license, err := os.ReadFile(opts.license)
	if err != nil {
		return nil, fmt.Errorf("read license: %w", err)
	}

	notices, err := os.ReadFile(opts.notices)
	if err != nil {
		return nil, fmt.Errorf("read notices: %w", err)
	}

	var buf bytes.Buffer

	archive := zip.NewWriter(&buf)

	err = errors.Join(
		add(archive, "manifest.json", fileMode, about),
		add(archive, entry, execMode, program),
		add(archive, "LICENSE", fileMode, license),
		add(archive, "THIRD-PARTY-NOTICES.txt", fileMode, notices),
		archive.Close(),
	)
	if err != nil {
		return nil, fmt.Errorf("zip: %w", err)
	}

	return buf.Bytes(), nil
}

func add(archive *zip.Writer, name string, mode fs.FileMode, data []byte) error {
	header := new(zip.FileHeader)
	header.Name, header.Method = name, zip.Deflate
	header.SetMode(mode)

	file, err := archive.CreateHeader(header)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}

	_, err = file.Write(data)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}

	return nil
}
