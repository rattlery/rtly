package claims

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
)

func Toolchain(dir string) (string, error) {
	if IsBazel(dir) || namesLibrary(dir) {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", fmt.Errorf("%w: %w", ErrBad, err)
		}

		root, err := core.Workspace(abs)
		if err != nil {
			return "", err //nolint:wrapcheck // core wraps its own errors
		}

		got, err := compilerFor(root)

		return got.hash, err
	}

	path, err := exec.LookPath(tool)
	if err != nil {
		return "", ErrNoAntt
	}

	return fileHash(path, tool)
}

// ProjectCompiler is the hash of the compiler dir builds with, or empty when there is none to read.
func ProjectCompiler(dir, rattlec string) string {
	if !strings.HasPrefix(rattlec, "rattle ") {
		path, err := exec.LookPath(tool)
		if err != nil {
			return ""
		}

		hash, _ := fileHash(path, tool) //nolint:errcheck // unknown is empty

		return hash
	}

	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}

	root, err := core.Workspace(abs)
	if err != nil {
		root = abs
	}

	got, _ := compilerFor(root) //nolint:errcheck // unknown is empty

	return got.hash
}

func fileHash(path, name string) (string, error) {
	binary, err := os.ReadFile(path) //nolint:gosec // an installed tool
	if err != nil {
		return "", fmt.Errorf("hash %s: %w", name, err)
	}

	sum := sha256.Sum256(binary)

	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// partly is the line for a workspace with a whole library left unproved, which one plan cannot show.
func partly(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}

	props, unproved, err := planned(abs)
	whole := func(name string) bool { return strings.HasSuffix(name, wholeLibrary) }

	if err != nil || !slices.ContainsFunc(unproved, whole) {
		return ""
	}

	return strings.NewReplacer("Partly proved. ", "", "Proved: ", "Still to be proved: ").
		Replace(describeParts(props, unproved))
}

func Detect(dir string) []string {
	if Unclaimed(dir) != "" {
		return nil
	}

	if !IsBazel(dir) {
		return []string{"proof claims come from antt when you publish"}
	}

	if line := partly(dir); line != "" {
		return []string{line}
	}

	abs, err := filepath.Abs(dir)
	if err != nil {
		return []string{err.Error()}
	}

	bundle, err := shipped(abs)
	if err != nil {
		return []string{plain(err).Error()}
	}

	if len(bundle.Libraries) == 0 {
		return nil
	}

	if len(bundle.Libraries) > 1 {
		return []string{
			fmt.Sprintf(
				"%d libraries will be claimed, each once the Bazel build proves it",
				len(bundle.Libraries),
			),
		}
	}

	return []string{
		bundle.Properties[0].Name + ", claimed once the Bazel build proves it",
		fmt.Sprintf(
			"%d unproved modules, %d declared axioms",
			len(bundle.Unproved),
			len(bundle.Libraries[0].Axioms),
		),
	}
}
