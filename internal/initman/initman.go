// Package initman writes rattlery.json for a project.
package initman

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/swap"
)

const (
	fileMode     = swap.FilePerm
	gitlabPrefix = "gitlab.com/"
)

var (
	ErrNoName = errors.New(
		"cannot work out the package name: pass --name <github.com/owner/name>",
	)
	ErrNoSource = errors.New("the project has no files to publish")
)

var remote = regexp.MustCompile(
	`(github|gitlab)\.com(?::\d+)?[:/]([^/\s]+)((?:/[^/\s]+?)+?)(?:\.git)?/?$`,
)

// space is the GitLab namespace, which may hold subgroups.
type origin struct{ name, host, space string }

type Options struct {
	Newest      func() string
	Released    func(*pack.Result) bool
	Name        string
	Version     string
	Description string
	License     string
	Toolchain   string
	Host        string
	//exhaustruct:optional
	LeftOut  string
	Keywords []string
	Notes    []string
	CI       bool
	//exhaustruct:optional
	Test bool
	//exhaustruct:optional
	Update   bool
	Prebuilt bool
	draft    bool
}

func Write(ctx context.Context, dir string, opts *Options) ([]byte, error) {
	return writeFrom(ctx, dir, dir, opts)
}

// writeFrom states the dependencies of the project in from, which a copy in dir does not hold.
func writeFrom(ctx context.Context, dir, from string, opts *Options) ([]byte, error) {
	if opts.Name == "" {
		found := remoteOf(ctx, dir)
		if found.name == "" {
			return nil, ErrNoName
		}

		opts.Name, opts.Host = found.name, found.host
	}

	shorten(opts)

	src, err := sourceHash(dir)
	if err != nil {
		return nil, err
	}

	resolve := pack.Deps
	if opts.draft {
		resolve = pack.Known
	}

	deps, err := depsOf(from, strings.ToLower(opts.Name), resolve)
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
		Files:       []manifest.File{{Role: sourceRole, Hash: src.Hash, Size: src.Size}},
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

	err = swap.File(filepath.Join(dir, pack.ManifestFile), out, fileMode)
	if err != nil {
		return nil, fmt.Errorf("write manifest: %w", err)
	}

	return out, nil
}

// Refusal says why the hub's rules refuse what opts states, before a toolchain is known.
func Refusal(opts *Options) error {
	zero := manifest.FormatHash([32]byte{})

	_, code := manifest.CacheKey(manifest.Manifest{
		Name:        strings.ToLower(opts.Name),
		Version:     opts.Version,
		Description: opts.Description,
		License:     opts.License,
		Keywords:    opts.Keywords,
		Toolchain:   zero,
		CacheKey:    "",
		Deps:        nil,
		Files:       []manifest.File{{Role: sourceRole, Hash: zero, Size: 1}},
	})
	if code != "" {
		return pack.Refused(code, nil) //nolint:wrapcheck // worded by pack
	}

	return nil
}

// BadGiven is the first value in given that no manifest can hold, tidied as Write would, or "".
func BadGiven(given *Options) manifest.Code {
	probe := *given
	probe.Notes = nil
	dashName(&probe)
	shorten(&probe)

	if probe.Version != "" {
		probe.Version = spelledOut(probe.Version)
	}

	zero := manifest.FormatHash([32]byte{})
	fine := manifest.Manifest{
		Name: "github.com/owner/name", Version: firstVersion, Description: "A package.",
		License: "MIT", Keywords: nil, Toolchain: zero, CacheKey: "", Deps: nil,
		Files: []manifest.File{{Role: sourceRole, Hash: zero, Size: 1}},
	}

	for _, one := range []struct {
		put   func(*manifest.Manifest)
		code  manifest.Code
		given bool
	}{
		{func(m *manifest.Manifest) { m.Name = strings.ToLower(probe.Name) }, manifest.CodeName, probe.Name != ""},
		{func(m *manifest.Manifest) { m.Version = probe.Version }, manifest.CodeVersion, probe.Version != ""},
		{
			func(m *manifest.Manifest) { m.Description = probe.Description },
			manifest.CodeDescription, probe.Description != "",
		},
		{func(m *manifest.Manifest) { m.Keywords = probe.Keywords }, manifest.CodeKeywords, probe.Keywords != nil},
		{func(m *manifest.Manifest) { m.License = probe.License }, manifest.CodeLicense, probe.License != ""},
		{func(m *manifest.Manifest) { m.Toolchain = probe.Toolchain }, manifest.CodeToolchain, probe.Toolchain != ""},
	} {
		if !one.given {
			continue
		}

		man := fine
		one.put(&man)

		_, code := manifest.CacheKey(man)
		if code == one.code {
			return code
		}
	}

	return ""
}

func remoteOf(ctx context.Context, dir string) origin {
	out, err := pack.Git(ctx, dir, "remote", "get-url", "origin")
	if errors.Is(err, exec.ErrNotFound) {
		out, err = []byte(configOrigin(dir)), nil
	}

	if err != nil {
		return origin{"", "", ""}
	}

	match := remote.FindStringSubmatch(strings.TrimSpace(string(out)))
	if len(match) == 0 || match[1] == hostGitHub && strings.Count(match[3], "/") > 1 {
		return origin{"", unknownHost, ""}
	}

	if match[1] == hostGitLab {
		space := path.Join(match[2], path.Dir(match[3]))

		return origin{
			gitlabPrefix + path.Join(match[2], match[3]),
			hostGitLab,
			strings.ToLower(space),
		}
	}

	return origin{lock.ShortHost + match[2] + "/" + path.Base(match[3]), match[1], ""}
}

// Repository is the package name of dir's origin remote, or empty.
func Repository(ctx context.Context, dir string) string {
	return remoteOf(ctx, dir).name
}

// HostName is the full name of owner/name in dir: gitlab.com's under such an origin.
func HostName(ctx context.Context, dir, short string) string {
	if strings.Count(short, "/") > 1 || remoteOf(ctx, dir).host == hostGitLab {
		return gitlabPrefix + short
	}

	return lock.ShortHost + short
}

// Unpublishable is the warning for a name the hub does not take yet, or empty.
func Unpublishable(name string) string {
	scope, pkg := lock.SplitName(name)
	if !manifest.HasHost(scope) || strings.HasPrefix(name, lock.ShortHost) || OnGitLab(name) {
		return ""
	}

	return fmt.Sprintf(
		"the hub takes only github.com and gitlab.com names for now, so %s cannot be published yet: "+
			"to publish under your GitHub name, run rtly init --name github.com/<you>/%s",
		name,
		pkg,
	)
}

// OnGitLab tells whether a package name is a gitlab.com one.
func OnGitLab(name string) bool { return strings.HasPrefix(name, gitlabPrefix) }

// GitLabSpace is the namespace that dir's gitlab.com origin belongs to, or empty.
func GitLabSpace(ctx context.Context, dir string) string {
	return remoteOf(ctx, dir).space
}

func sourceHash(dir string) (archive.Source, error) {
	listing := pack.NewListing(dir)

	files, err := listing.Sources()
	if err != nil {
		return archive.Source{}, fmt.Errorf("list files: %w", err)
	}

	if len(files) == 0 {
		return archive.Source{}, ErrNoSource
	}

	src, err := listing.SourceOf()
	if err != nil {
		return archive.Source{}, fmt.Errorf("hash source: %w", err)
	}

	return src, nil
}
