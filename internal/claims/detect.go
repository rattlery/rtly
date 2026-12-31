package claims

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/pack"
)

// HasToolchain tells that a check of the project in dir finds its compiler, without hashing it.
func HasToolchain(dir string) bool {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return false
	}

	read := present()

	root, err := core.Workspace(abs)
	if err == nil {
		_, err = findCompiler(root, read)

		return err == nil
	}

	_, err = Antt()

	return err == nil
}

func Toolchain(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrBad, err)
	}

	listing := pack.NewListing(abs)
	if libraryIn(listing) || namesLibrary(listing) {
		root, unrooted := workspace(abs)
		if unrooted != nil {
			return "", unrooted
		}

		got, failed := compilerFor(root)

		return got.hash, failed
	}

	path, err := Antt()
	if errors.Is(err, ErrNoOwn) {
		return "", ErrNoOwn
	}

	if err != nil {
		return "", ErrNoAntt
	}

	return fileHash(path, tool)
}

// ProjectCompiler is the hash of the compiler dir builds with, or empty when there is none to read.
func ProjectCompiler(dir, rattlec string) string {
	if !strings.HasPrefix(rattlec, "rattle ") {
		path, err := Antt()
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
func partly(listing *pack.Listing) string {
	props, unproved, err := planned(listing)
	whole := func(name string) bool { return strings.HasSuffix(name, wholeLibrary) }

	if err != nil || !slices.ContainsFunc(unproved, whole) {
		return ""
	}

	return strings.NewReplacer("Partly proved. ", "", "Proved: ", "Still to be proved: ").
		Replace(describeParts(props, unproved))
}

func Detect(dir string) []string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return []string{err.Error()}
	}

	listing := pack.NewListing(abs)
	if unclaimedIn(listing) != "" || !libraryIn(listing) {
		return nil
	}

	if line := partly(listing); line != "" {
		return []string{line}
	}

	bundle, err := shipped(listing)
	if err != nil {
		return []string{plain(err).Error()}
	}

	if len(bundle.Libraries) == 0 {
		return nil
	}

	if len(bundle.Libraries) > 1 {
		return []string{
			fmt.Sprintf(
				"%d libraries will be claimed once the Bazel build proves all of them",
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
