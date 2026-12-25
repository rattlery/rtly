// Package claims gathers what a project proves, from the antt checker or a Bazel build.
package claims

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"

	core "github.com/rattlery/core/claims"
)

const tool = "antt"

var (
	ErrNoAntt = errors.New(
		"the Rattle toolchain is not on your PATH. " + installAdvice(runtime.GOOS, runtime.GOARCH,
			"Run: rtly toolchain install, then run: export PATH=\"$HOME/.rattle/bin:$PATH\""),
	)
	ErrBad     = core.ErrBad
	ErrRefused = core.ErrRefused
)

// ProvesWithBazel tells whether Gather proves dir with Bazel.
func ProvesWithBazel(dir string) bool {
	return isToolchain(dir) || HasSource(dir) && IsBazel(dir)
}

func Gather(ctx context.Context, dir string) (Report, error) {
	return GatherWith(ctx, dir, ExecBazel)
}

// GatherWith is Gather with run in place of Bazel.
func GatherWith(ctx context.Context, dir string, run Runner) (Report, error) {
	if ProvesWithBazel(dir) {
		return GatherBazel(ctx, dir, run)
	}

	raw, err := gatherRest(ctx, dir)

	return Report{Claims: raw, Libraries: nil, Warnings: nil}, err
}

func gatherRest(ctx context.Context, dir string) ([]byte, error) {
	if !HasSource(dir) {
		hash, err := Toolchain(dir)
		if err != nil {
			return nil, err
		}

		return Empty(hash)
	}

	path, err := exec.LookPath(tool)
	if err != nil {
		return nil, ErrNoAntt
	}

	args := []string{"report", dir, "--no-cache"}
	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // path from LookPath

	var out, errs bytes.Buffer

	cmd.Stdout, cmd.Stderr = &out, &errs

	err = cmd.Run()
	if err != nil && out.Len() == 0 {
		return nil, fmt.Errorf("antt failed: %w: %s", err, bytes.TrimSpace(errs.Bytes()))
	}

	hash, err := fileHash(path, tool)
	if err != nil {
		return nil, err
	}

	raw, err := core.Convert(out.Bytes(), hash)
	if err != nil {
		return nil, plain(err)
	}

	return raw, nil
}
