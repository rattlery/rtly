// Package initman writes rattlery.json for a project.
package initman

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/pack"
)

const fileMode = 0o600

var (
	ErrNoName   = errors.New("cannot work out the package name: pass --name <owner/name>")
	ErrNoSource = errors.New("the project has no files to publish")
)

var remote = regexp.MustCompile(`(github|gitlab)\.com[:/]([^/\s]+)/([^/\s]+?)(?:\.git)?/?$`)

type origin struct{ name, host string }

type Options struct {
	Name        string
	Version     string
	Description string
	License     string
	Toolchain   string
	Host        string
	Keywords    []string
	Notes       []string
	CI          bool
	Prebuilt    bool
}

func Write(ctx context.Context, dir string, opts *Options) ([]byte, error) {
	if opts.Name == "" {
		found := remoteOf(ctx, dir)
		if found.name == "" {
			return nil, ErrNoName
		}

		opts.Name, opts.Host = found.name, found.host
	}

	src, err := sourceHash(dir)
	if err != nil {
		return nil, err
	}

	deps, err := depsOf(dir, strings.ToLower(opts.Name))
	if err != nil {
		return nil, err
	}

	man := manifest.Manifest{
		Name:        strings.ToLower(opts.Name),
		Version:     opts.Version,
		Description: opts.Description,
		License:     opts.License,
		Keywords:    opts.Keywords,
		Toolchain:   opts.Toolchain,
		CacheKey:    "",
		Deps:        deps,
		Files:       []manifest.File{{Role: "source", Hash: src.Hash, Size: src.Size}},
	}

	key, code := manifest.CacheKey(man)
	if code != "" {
		return nil, pack.Refused(code, nil) //nolint:wrapcheck // worded by pack
	}

	man.CacheKey = key

	out, err := manifest.Encode(man)
	if err != nil {
		return nil, fmt.Errorf("manifest refused: %w", err)
	}

	err = os.WriteFile(filepath.Join(dir, pack.ManifestFile), out, fileMode)
	if err != nil {
		return nil, fmt.Errorf("write manifest: %w", err)
	}

	return out, nil
}

func remoteOf(ctx context.Context, dir string) origin {
	args := []string{"-C", dir, "remote", "get-url", "origin"}
	//nolint:gosec // fixed command, dir is an argument
	cmd := exec.CommandContext(ctx, "git", args...)
	// Git hooks export GIT_DIR, which would point git at the calling repo instead of dir.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "GIT_DIR=") || strings.HasPrefix(kv, "GIT_WORK_TREE=") ||
			strings.HasPrefix(kv, "GIT_INDEX_FILE=") || strings.HasPrefix(kv, "GIT_COMMON_DIR=")
	})

	out, err := cmd.Output()
	if errors.Is(err, exec.ErrNotFound) {
		out, err = []byte(configOrigin(dir)), nil
	}

	if err != nil {
		return origin{"", ""}
	}

	match := remote.FindStringSubmatch(strings.TrimSpace(string(out)))
	if match == nil {
		return origin{"", unknownHost}
	}

	return origin{match[2] + "/" + match[3], match[1]}
}

func sourceHash(dir string) (archive.Source, error) {
	files, err := pack.Sources(dir)
	if err != nil {
		return archive.Source{}, fmt.Errorf("list files: %w", err)
	}

	if len(files) == 0 {
		return archive.Source{}, ErrNoSource
	}

	src, err := pack.SourceOf(dir)
	if err != nil {
		return archive.Source{}, fmt.Errorf("hash source: %w", err)
	}

	return src, nil
}
