// Package claims gathers what a project proves, from the antt checker or a Bazel build.
package claims

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"

	core "github.com/rattlery/core/claims"
)

const tool = "antt"

var (
	ErrNoAntt = errors.New(
		"antt is not on PATH: install the Rattle toolchain; publish needs x86-64 Linux",
	)
	ErrBad = core.ErrBad
)

func Gather(ctx context.Context, dir string) ([]byte, error) {
	if !HasSource(dir) {
		hash, err := Toolchain(dir)
		if err != nil {
			return nil, err
		}

		return Empty(hash)
	}

	if IsBazel(dir) {
		return GatherBazel(ctx, dir, ExecBazel)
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

	binary, err := os.ReadFile(path) //nolint:gosec // path from LookPath
	if err != nil {
		return nil, fmt.Errorf("hash antt: %w", err)
	}

	sum := sha256.Sum256(binary)

	hash := "sha256:" + hex.EncodeToString(sum[:])

	return core.Convert(out.Bytes(), hash) //nolint:wrapcheck // core wraps its own errors
}
