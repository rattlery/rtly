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

var remote = regexp.MustCompile(`github\.com[:/]([^/\s]+)/([^/\s]+?)(?:\.git)?/?$`)

type Options struct {
	Name        string
	Version     string
	Description string
	License     string
	Toolchain   string
}

func Write(ctx context.Context, dir string, opts *Options) ([]byte, error) {
	if opts.Name == "" {
		name, err := guessName(ctx, dir)
		if err != nil {
			return nil, err
		}

		opts.Name = name
	}

	src, err := sourceHash(dir)
	if err != nil {
		return nil, err
	}

	man := manifest.Manifest{
		Name:        strings.ToLower(opts.Name),
		Version:     opts.Version,
		Description: opts.Description,
		License:     opts.License,
		Toolchain:   opts.Toolchain,
		CacheKey:    "",
		Deps:        []manifest.Dep{},
		Files:       []manifest.File{{Role: "source", Hash: src.Hash, Size: src.Size}},
	}

	key, code := manifest.CacheKey(man)
	if code != "" {
		return nil, fmt.Errorf("manifest refused: %w", code)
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

func guessName(ctx context.Context, dir string) (string, error) {
	args := []string{"-C", dir, "remote", "get-url", "origin"}
	//nolint:gosec // fixed command, dir is an argument
	cmd := exec.CommandContext(ctx, "git", args...)
	// Git hooks export GIT_DIR, which would point git at the calling repo instead of dir.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "GIT_DIR=") || strings.HasPrefix(kv, "GIT_WORK_TREE=") ||
			strings.HasPrefix(kv, "GIT_INDEX_FILE=") || strings.HasPrefix(kv, "GIT_COMMON_DIR=")
	})

	out, err := cmd.Output()
	if err != nil {
		return "", ErrNoName
	}

	match := remote.FindStringSubmatch(strings.TrimSpace(string(out)))
	if match == nil {
		return "", ErrNoName
	}

	return match[1] + "/" + match[2], nil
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
