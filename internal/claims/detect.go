package claims

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func Toolchain(dir string) (string, error) {
	if IsBazel(dir) {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", fmt.Errorf("%w: %w", ErrBad, err)
		}

		root, err := workspace(abs)
		if err != nil {
			return "", err
		}

		return compilerHash(root)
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

	text, err := readBuild(dir)
	if err != nil {
		return nil
	}

	pkg, err := parseTarget(text)
	if err != nil {
		return []string{err.Error()}
	}

	return []string{
		memorySafe + ", proved by the Bazel build",
		fmt.Sprintf("%d unproved modules, %d declared axioms", len(pkg.unproved), len(pkg.axioms)),
	}
}
