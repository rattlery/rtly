// Package initman writes rattlery.json for a project.
package initman

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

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
		Files:       []manifest.File{{Role: "source", Hash: src.hash, Size: src.size}},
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

type source struct {
	hash string
	size int64
}

func sourceHash(dir string) (source, error) {
	files, err := pack.Sources(dir)
	if err != nil {
		return source{}, fmt.Errorf("list files: %w", err)
	}

	hasher := sha256.New()

	var total int64

	for _, file := range files {
		size, feedErr := feed(hasher, dir, file)
		if feedErr != nil {
			return source{}, feedErr
		}

		total += size
	}

	if total == 0 {
		return source{}, ErrNoSource
	}

	return source{hash: "sha256:" + hex.EncodeToString(hasher.Sum(nil)), size: total}, nil
}

func feed(dst io.Writer, dir string, file pack.File) (int64, error) {
	_, err := io.WriteString(dst, file.Path+"\x00"+strconv.FormatInt(file.Size, 10)+"\x00")
	if err != nil {
		return 0, fmt.Errorf("hash: %w", err)
	}

	full := filepath.Join(dir, filepath.FromSlash(file.Path))

	body, err := os.ReadFile(full) //nolint:gosec // listed by pack
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", file.Path, err)
	}

	_, err = dst.Write(body)
	if err != nil {
		return 0, fmt.Errorf("hash: %w", err)
	}

	return int64(len(body)), nil
}
