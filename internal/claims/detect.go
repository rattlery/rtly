package claims

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/toolchain"
)

func Toolchain(dir string) (string, error) {
	if IsBazel(dir) {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", fmt.Errorf("%w: %w", ErrBad, err)
		}

		root, err := core.Workspace(abs)
		if err != nil {
			return "", err //nolint:wrapcheck // core wraps its own errors
		}

		return compilerHash(root)
	}

	path, err := exec.LookPath(tool)
	if err != nil {
		return "", ErrNoAntt
	}

	return fileHash(path, tool)
}

var rattleModule = regexp.MustCompile(`(?m)^\s*module\(\s*name\s*=\s*"rattle"`)

// The rattle module has no local_path_override for itself, so the installed compiler builds it.
func compilerHash(root string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(root, "MODULE.bazel")) //nolint:gosec // the workspace
	if err != nil || !rattleModule.Match(raw) {
		return core.CompilerHash(root) //nolint:wrapcheck // core wraps its own errors
	}

	home, err := toolchain.DefaultRoot()
	if err != nil {
		return "", err //nolint:wrapcheck // worded by toolchain
	}

	return fileHash(filepath.Join(home, "bin", "rattle"), "rattle")
}

func fileHash(path, name string) (string, error) {
	binary, err := os.ReadFile(path) //nolint:gosec // an installed tool
	if err != nil {
		return "", fmt.Errorf("hash %s: %w", name, err)
	}

	sum := sha256.Sum256(binary)

	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func Detect(dir string) []string {
	if !IsBazel(dir) {
		return []string{"proof claims come from antt when you publish"}
	}

	_, plan, err := Package(dir, "")
	if err != nil {
		return []string{err.Error()}
	}

	return []string{
		plan.Properties[0].Name + ", proved by the Bazel build",
		fmt.Sprintf(
			"%d unproved modules, %d declared axioms",
			len(plan.Unproved),
			len(plan.Axioms),
		),
	}
}
