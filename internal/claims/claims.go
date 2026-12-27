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
	"github.com/rattlery/rtly/internal/toolchain"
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

func Gather(ctx context.Context, dir string) (Report, error) {
	if isToolchain(dir) || HasSource(dir) && IsBazel(dir) {
		return GatherBazel(ctx, dir, ExecBazel)
	}

	raw, warnings, err := gatherRest(ctx, dir)

	return Report{Claims: raw, Libraries: nil, Warnings: warnings}, err
}

// Antt is the antt of the toolchain rtly installed, or else the one on PATH.
func Antt() (string, error) {
	if own := ownAntt(); own != "" {
		return own, nil
	}

	return exec.LookPath(tool) //nolint:wrapcheck // callers word their own
}

func ownAntt() string {
	home, err := toolchain.DefaultRoot()
	if err != nil {
		return ""
	}

	return toolchain.Linked(home, tool)
}

// OtherAntt says which antt is used when rtly has none of its own, or empty.
func OtherAntt() string {
	path, err := Antt()
	if err != nil || path == ownAntt() {
		return ""
	}

	return "rtly has no Rattle toolchain of its own installed, so it uses the antt on your PATH: " + path
}

// AnttNote is OtherAntt for a folder whose claims come from antt, else empty.
func AnttNote(dir string) string {
	if isToolchain(dir) || IsBazel(dir) || !HasSource(dir) && namesLibrary(dir) {
		return ""
	}

	return OtherAntt()
}

// gatherRest claims nothing, with a warning, where antt cannot report on the source.
func gatherRest(ctx context.Context, dir string) ([]byte, []string, error) {
	var warnings []string

	if HasSource(dir) {
		raw, err := anttClaims(ctx, dir)
		if err == nil || ctx.Err() != nil {
			return raw, nil, err
		}

		warnings = []string{"no proofs are claimed, since " + err.Error()}
	}

	hash, err := Toolchain(dir)
	if err != nil {
		return nil, nil, err
	}

	raw, err := Empty(hash)

	return raw, warnings, err
}

func anttClaims(ctx context.Context, dir string) ([]byte, error) {
	path, err := Antt()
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
