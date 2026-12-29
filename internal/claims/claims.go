// Package claims gathers what a project proves, from the antt checker or a Bazel build.
package claims

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/pack"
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
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Report{}, fmt.Errorf("%w: %w", ErrBad, err)
	}

	listing := pack.NewListing(abs)
	if isToolchain(dir) || libraryIn(listing) {
		return GatherBazel(ctx, dir, ExecBazel)
	}

	return gatherRest(dir)
}

// Antt is the antt of the toolchain rtly installed, or else the one on PATH.
func Antt() (string, error) {
	if agent.LocalCompiler() {
		return ownBuiltAntt()
	}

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
	if err != nil || path == ownAntt() || agent.LocalCompiler() {
		return ""
	}

	return "rtly has no Rattle toolchain of its own installed, so it uses the antt on your PATH: " + path
}

func gatherRest(dir string) (Report, error) {
	hash, err := Toolchain(dir)
	if err != nil {
		return Report{}, err
	}

	raw, err := Empty(hash)

	return Report{Claims: raw, Libraries: nil, Warnings: nil, TestsFailed: nil}, err
}
