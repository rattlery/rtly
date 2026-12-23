package claims

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/pack"
)

const (
	buildDirPerm = 0o750
	programPerm  = 0o700
	rustChannel  = "--@rules_rust//rust/toolchain/channel=nightly"
)

// isToolchain goes by the manifest's name alone, never by the folders, as the hub does.
func isToolchain(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, pack.ManifestFile)) //nolint:gosec // the project
	if err != nil {
		return false
	}

	var man struct {
		Name string `json:"name"`
	}

	return json.Unmarshal(raw, &man) == nil && man.Name == core.ToolchainPackage
}

func gatherStandard(ctx context.Context, abs string, run Runner) (Report, error) {
	bundle, err := core.Published(core.ToolchainPackage, abs)
	if err != nil {
		return Report{}, err //nolint:wrapcheck // core wraps its own errors
	}

	root := filepath.Join(abs, filepath.FromSlash(core.ToolchainTree))
	compiler := filepath.Join(root, "build", "rattle")

	remove, err := placeCompiler(abs, compiler)
	if err != nil {
		return Report{}, err
	}

	report, err := buildStandard(ctx, root, compiler, &bundle, run)

	return report, errors.Join(err, remove())
}

func buildStandard(
	ctx context.Context,
	root, compiler string,
	bundle *core.Bundle,
	run Runner,
) (Report, error) {
	hash, err := fileHash(compiler, "rattle")
	if err != nil {
		return Report{}, err
	}

	err = prove(ctx, nightly(run), root, root, nil, bundle.Libraries)
	if err != nil {
		return Report{}, err
	}

	raw, err := bundle.Claims(root, hash)
	if err != nil {
		return Report{}, err //nolint:wrapcheck // core wraps its own errors
	}

	return Report{Claims: raw, Libraries: summary(bundle.Libraries), Warnings: nil}, nil
}

// The Rattle tree builds only with this channel, which its .bazelrc sets and rtly does not read.
func nightly(run Runner) Runner {
	return func(ctx context.Context, dir string, args ...string) error {
		return run(ctx, dir, slices.Insert(slices.Clone(args), 1, rustChannel)...)
	}
}

// The Rattle tree's build takes its compiler from build/rattle, where the package holds it in bin.
// A copy made here is removed again, so it is never packed as a source file.
func placeCompiler(abs, target string) (func() error, error) {
	_, err := os.Stat(target)
	if err == nil {
		return func() error { return nil }, nil
	}

	folder := filepath.Dir(target)
	_, err = os.Stat(folder)
	made := errors.Is(err, fs.ErrNotExist)

	data, err := os.ReadFile(filepath.Join(abs, "bin", "rattle")) //nolint:gosec // the project
	if err != nil {
		return nil, fmt.Errorf("%w: the toolchain package's compiler: %w", core.ErrBad, err)
	}

	err = os.MkdirAll(folder, buildDirPerm)
	if err != nil {
		return nil, fmt.Errorf("make build folder: %w", err)
	}

	err = os.WriteFile(target, data, programPerm) //nolint:gosec // a program has to be executable
	if err != nil {
		return nil, fmt.Errorf("copy the compiler: %w", err)
	}

	return func() error {
		if made {
			return os.RemoveAll(folder)
		}

		return os.Remove(target)
	}, nil
}
