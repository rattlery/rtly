package bazel

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rattlery/rtly/internal/pkgdir"
)

// swaps names the files of the project that change the program that builds.
func swaps(dir string) []string {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}

	defer func() { _ = root.Close() }() //nolint:errcheck // only looked at

	var out []string

	// Root asks no host that a link on the way may name.
	for _, name := range []string{"tools/bazel", ".bazeliskrc"} {
		_, err = root.Lstat(name)
		if !errors.Is(err, fs.ErrNotExist) {
			out = append(out, name)
		}
	}

	if forked(dir, root) {
		out = append(out, ".bazelversion")
	}

	info, err := root.Lstat(rattlePath)
	if errors.Is(err, fs.ErrNotExist) {
		return out
	}

	if err == nil && info.Mode()&fs.ModeSymlink != 0 {
		target, readErr := root.Readlink(rattlePath)
		if readErr == nil && madeByRtly(target) {
			return out
		}
	}

	return append(out, rattlePath)
}

// forked tells that .bazelversion has Bazelisk fetch another maker's Bazel, written maker/version.
func forked(dir string, root *os.Root) bool {
	const name = ".bazelversion"

	if pkgdir.Strange(dir, name) != "" {
		return true
	}

	text, err := fs.ReadFile(root.FS(), name)

	return err == nil && strings.Contains(string(text), "/")
}

// madeByRtly tells that a link leads to a workspace of rtly toolchain, or to the user's own build.
func madeByRtly(target string) bool {
	own := os.Getenv("RATTLE_HOME")
	if own != "" && filepath.Clean(target) == filepath.Join(own, rattleModule) {
		return true
	}

	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(target) {
		return false
	}

	_, inside := below(filepath.Join(home, ".rattle", "workspaces"), target)

	return inside
}
