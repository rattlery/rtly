package claims

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	core "github.com/rattlery/core/claims"
)

const (
	bazelTool = "bazel"
	tailBytes = 2000
)

var (
	ErrNoBazel = errors.New(
		"bazel is not on PATH: install the Rattle toolchain; publish needs x86-64 Linux",
	)
	ErrBuild = core.ErrBuild
)

type Runner func(ctx context.Context, root string, args ...string) error

func IsBazel(dir string) bool {
	return HasLibrary(dir)
}

func ExecBazel(ctx context.Context, root string, args ...string) error {
	path, err := exec.LookPath(bazelTool)
	if err != nil {
		return ErrNoBazel
	}

	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // path from LookPath

	var out bytes.Buffer

	cmd.Dir, cmd.Stdout, cmd.Stderr = root, &out, &out

	err = cmd.Run()
	if err != nil {
		text := strings.TrimSpace(out.String())
		text = text[max(0, len(text)-tailBytes):]

		return fmt.Errorf("%w: bazel %s: %w: %s", ErrBuild, strings.Join(args, " "), err, text)
	}

	return nil
}

func FromSource(dir, hash, hint, folder string) ([]byte, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", core.ErrBad, err)
	}

	if !HasSource(abs) {
		return Empty(hash)
	}

	_, plan, err := PackageIn(abs, hint, folder)
	if err != nil {
		return nil, err
	}

	return plan.Claims(abs, hash) //nolint:wrapcheck // core wraps its own errors
}

func GatherBazel(ctx context.Context, dir string, run Runner) ([]byte, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", core.ErrBad, err)
	}

	abs, plan, err := Package(abs, filepath.Base(abs))
	if err != nil {
		return nil, err
	}

	root, err := core.Workspace(abs)
	if err != nil {
		return nil, err //nolint:wrapcheck // core wraps its own errors
	}

	hash, err := core.CompilerHash(root)
	if err != nil {
		return nil, err //nolint:wrapcheck // core wraps its own errors
	}

	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", core.ErrBad, err)
	}

	label := "//" + strings.TrimPrefix(filepath.ToSlash(rel), ".")

	err = prove(ctx, run, root, label, &plan)
	if err != nil {
		return nil, err
	}

	return plan.Claims(root, hash) //nolint:wrapcheck // core wraps its own errors
}

func prove(ctx context.Context, run Runner, root, label string, plan *core.Plan) error {
	err := run(ctx, root, "build", label+":"+plan.Library)
	if err != nil {
		return err
	}

	for _, name := range plan.Tests {
		err = run(ctx, root, "test", label+":"+name)
		if err != nil {
			return err
		}
	}

	return nil
}
