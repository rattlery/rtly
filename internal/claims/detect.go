package claims

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	core "github.com/rattlery/core/claims"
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

		return core.CompilerHash(root) //nolint:wrapcheck // core wraps its own errors
	}

	path, err := exec.LookPath(tool)
	if err != nil {
		return "", ErrNoAntt
	}

	binary, err := os.ReadFile(path) //nolint:gosec // path from LookPath
	if err != nil {
		return "", fmt.Errorf("hash antt: %w", err)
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
