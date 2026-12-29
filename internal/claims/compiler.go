package claims

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/toolchain"
)

var ErrNoToolchain = errors.New(
	"MODULE.bazel has no local_path_override for rattle and no toolchain is installed: " +
		installAdvice(runtime.GOOS, runtime.GOARCH, installByHand()),
)

func installByHand() string {
	if agent.LocalCompiler() {
		return SetOwn
	}

	return "run rtly toolchain install"
}

var errNoLine = errors.New("MODULE.bazel has no local_path_override for rattle")

// installAdvice is here on x86-64 Linux, the one system the toolchain runs on.
func installAdvice(goos, goarch, here string) string {
	if goos == "linux" && goarch == "amd64" {
		return here
	}

	return "the toolchain runs on x86-64 Linux only, so publish from CI (rtly init --ci writes the file)"
}

var (
	// The rattle module has no local_path_override for itself, so the installed compiler builds it.
	rattleModule   = regexp.MustCompile(`(?m)^\s*module\(\s*name\s*=\s*"rattle"`)
	rattleOverride = regexp.MustCompile(
		`(?m)^[^#\n]*\blocal_path_override\s*\([^)]*\bmodule_name\s*=\s*["']rattle["']`,
	)
)

// noToolchainError is ErrNoToolchain for a workspace whose own override holds no compiler.
type noToolchainError struct{ cause error }

func (e noToolchainError) Error() string {
	return e.cause.Error() + ", and no toolchain is installed: " +
		installAdvice(runtime.GOOS, runtime.GOARCH, installByHand())
}

func (e noToolchainError) Unwrap() []error { return []error{e.cause, ErrNoToolchain} }

// goneError is ErrNoToolchain for a line of rtly's own that leads nowhere.
type goneError struct{ line int }

func (e goneError) Error() string {
	return fmt.Sprintf("%s line %d names a toolchain folder that is not here, "+
		"and no toolchain is installed: %s",
		moduleFile, e.line, installAdvice(runtime.GOOS, runtime.GOARCH, installByHand()))
}

func (goneError) Unwrap() error { return ErrNoToolchain }

// OwnLineGone tells that err already names the override line whose folder is not here.
func OwnLineGone(err error) bool {
	var gone goneError

	return errors.As(err, &gone)
}

type compiler struct {
	hash    string
	warning string
	flags   []string
}

var rattleDep = regexp.MustCompile(
	`(?m)^[^#\n]*\bbazel_dep\s*\([^)]*\bname\s*=\s*["']rattle["']`,
)

// NeedsOverride tells whether dir's own bazel command would not find the rattle module.
func NeedsOverride(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, moduleFile)) //nolint:gosec // the project

	return err == nil && rattleDep.Match(raw) && !rattleOverride.Match(raw)
}

// compilerFor uses the workspace's own override, or else hands Bazel the installed toolchain.
func compilerFor(root string) (compiler, error) {
	raw, err := os.ReadFile(filepath.Join(root, moduleFile)) //nolint:gosec // the workspace
	if err == nil && rattleModule.Match(raw) {
		home, homeErr := toolchain.DefaultRoot()
		if homeErr != nil {
			return compiler{}, homeErr //nolint:wrapcheck // worded by toolchain
		}

		path := filepath.Join(home, "bin", "rattle")

		if agent.LocalCompiler() {
			own := OwnRattle()
			if own == "" {
				return compiler{}, ErrNoOwn
			}

			path = filepath.Join(own, "build", "rattle")
		}

		hash, hashErr := fileHash(path, "rattle")

		return compiler{hash: hash, flags: nil, warning: ""}, hashErr
	}

	if err != nil || rattleOverride.Match(raw) {
		return overridden(root)
	}

	return installed()
}

// overridden uses the override's compiler, or the installed one when that folder has none.
func overridden(root string) (compiler, error) {
	line, found := rattleLine(root)
	linked := found && line.path == Link

	// RATTLE_HOME wins over the link rtly makes, as it does without any override.
	if linked && OwnRattle() != "" || found && ourOwnLeftOut(root, line.path) {
		return installed()
	}

	hash, err := core.CompilerHash(root)
	if !errors.Is(err, fs.ErrNotExist) {
		out := compiler{hash: hash, flags: nil, warning: ""}

		return out, err //nolint:wrapcheck // core's wording
	}

	return instead(line, found, err)
}

// ourOwnLeftOut tells that path holds a toolchain of rtly's, which the user turned off.
func ourOwnLeftOut(root, path string) bool {
	return agent.LocalCompiler() && toolchain.Packaged(folderOf(root, path))
}

// instead stands in for an override that has no compiler.
// The link is made by rtly toolchain install, and a fresh clone has none yet.
func instead(line override, found bool, cause error) (compiler, error) {
	linked := found && line.path == Link
	got, installedErr := installed()

	switch {
	case errors.Is(installedErr, ErrNoOwn):
		return compiler{}, installedErr
	case errors.As(installedErr, new(pathOnlyError)):
		return compiler{}, pathOnlyError{cause: cause}
	case errors.Is(installedErr, ErrNoToolchain) && found && ownPath(line.path):
		return compiler{}, goneError{line: line.line}
	case linked:
		return got, installedErr
	case installedErr != nil:
		return compiler{}, noToolchainError{cause: cause}
	}

	got.warning = "MODULE.bazel's local_path_override for rattle names a folder with no " +
		"build/rattle, so the installed toolchain is used"

	return got, nil
}

func installed() (compiler, error) {
	home, err := toolchain.DefaultRoot()
	if err != nil {
		return compiler{}, err //nolint:wrapcheck // worded by toolchain
	}

	workspace, err := rattleWorkspace(home)
	if err != nil {
		return compiler{}, err
	}

	hash, err := fileHash(filepath.Join(workspace, "build", "rattle"), "rattle")
	if err != nil {
		return compiler{}, fmt.Errorf("installed toolchain: %w", err)
	}

	return compiler{
		hash: hash, flags: []string{"--override_module=rattle=" + workspace}, warning: "",
	}, nil
}

// rattleWorkspace is the rattle module to build with, the user's own first.
func rattleWorkspace(home string) (string, error) {
	workspace := OwnRattle()
	if workspace != "" {
		return workspace, nil
	}

	if agent.LocalCompiler() {
		return "", ErrNoOwn
	}

	workspace, err := toolchain.Workspace(home)
	if err == nil {
		return workspace, nil
	}

	workspace = filepath.Join(os.Getenv("RATTLE_HOME"), "rattle")
	if hasRattle(workspace) {
		return workspace, nil
	}

	if PathOnly() != nil {
		return "", pathOnlyError{cause: errNoLine}
	}

	return "", ErrNoToolchain
}

// OwnRattle is the built rattle module under RATTLE_HOME, or empty.
func OwnRattle() string {
	workspace := filepath.Join(os.Getenv("RATTLE_HOME"), "rattle")

	_, err := os.Stat(filepath.Join(workspace, "build", "rattle")) //nolint:gosec // RATTLE_HOME
	if err != nil || !hasRattle(workspace) ||
		agent.LocalCompiler() && toolchain.Packaged(workspace) {
		return ""
	}

	return workspace
}

func hasRattle(workspace string) bool {
	raw, err := os.ReadFile(filepath.Join(workspace, moduleFile)) //nolint:gosec // RATTLE_HOME

	return filepath.IsAbs(workspace) && err == nil && rattleModule.Match(raw)
}
