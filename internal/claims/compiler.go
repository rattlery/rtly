package claims

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/toolchain"
)

var ErrNoToolchain = errors.New(
	"MODULE.bazel has no local_path_override for rattle and no toolchain is installed: " +
		"run rtly toolchain install",
)

var (
	// The rattle module has no local_path_override for itself, so the installed compiler builds it.
	rattleModule   = regexp.MustCompile(`(?m)^\s*module\(\s*name\s*=\s*"rattle"`)
	rattleOverride = regexp.MustCompile(
		`(?m)^[^#\n]*\blocal_path_override\s*\([^)]*\bmodule_name\s*=\s*["']rattle["']`,
	)
)

type compiler struct {
	hash  string
	flags []string
}

// compilerFor uses the workspace's own override, or else hands Bazel the installed toolchain.
func compilerFor(root string) (compiler, error) {
	raw, err := os.ReadFile(filepath.Join(root, moduleFile)) //nolint:gosec // the workspace
	if err == nil && rattleModule.Match(raw) {
		home, homeErr := toolchain.DefaultRoot()
		if homeErr != nil {
			return compiler{}, homeErr //nolint:wrapcheck // worded by toolchain
		}

		hash, hashErr := fileHash(filepath.Join(home, "bin", "rattle"), "rattle")

		return compiler{hash: hash, flags: nil}, hashErr
	}

	if err != nil || rattleOverride.Match(raw) {
		hash, hashErr := core.CompilerHash(root)

		return compiler{
			hash:  hash,
			flags: nil,
		}, hashErr //nolint:wrapcheck // core wraps its own errors
	}

	return installed()
}

func installed() (compiler, error) {
	home, err := toolchain.DefaultRoot()
	if err != nil {
		return compiler{}, err //nolint:wrapcheck // worded by toolchain
	}

	workspace, err := toolchain.Workspace(home)
	if err != nil {
		workspace = filepath.Join(os.Getenv("RATTLE_HOME"), "rattle")
		if !hasRattle(workspace) {
			return compiler{}, ErrNoToolchain
		}
	}

	hash, err := fileHash(filepath.Join(workspace, "build", "rattle"), "rattle")
	if err != nil {
		return compiler{}, fmt.Errorf("installed toolchain: %w", err)
	}

	return compiler{hash: hash, flags: []string{"--override_module=rattle=" + workspace}}, nil
}

func hasRattle(workspace string) bool {
	raw, err := os.ReadFile(filepath.Join(workspace, moduleFile)) //nolint:gosec // RATTLE_HOME

	return filepath.IsAbs(workspace) && err == nil && rattleModule.Match(raw)
}
