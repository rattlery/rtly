package pkgdir

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// ownMost is far above any file of a project that rtly reads.
const ownMost = 8 << 20

// readByItself lists the files that the language server reads without being asked to.
func readByItself(dir string) []string {
	more, _ := fs.Glob(os.DirFS(dir), "*.bazelrc") //nolint:errcheck // the pattern is good

	return slices.Concat([]string{
		"rtly.toml", "rtly.lock", "MODULE.bazel", "rattlery.json", ".bazelrc", ".bazelignore",
		".rtly/bazelrc", ".rtly/std.bazelrc", ".rtly/override.bazelrc",
		".rtly/checkpoint", ".rtly/witnessed", "vendor/rtly/checkpoint",
	}, more)
}

// Strange names a file of the project in dir that must not be read: a link that leaves the
// project, anything but a regular file, or a huge one. No link is followed out of dir. Without
// names it looks at every file the language server reads by itself.
func Strange(dir string, names ...string) string {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return ""
	}

	defer func() { _ = root.Close() }() //nolint:errcheck // only looked at

	all := len(names) == 0
	if all {
		names = readByItself(dir)
	}

	if odd := strangeKept(root); all && odd != "" {
		return odd
	}

	return strangeNamed(root, names)
}

func strangeNamed(root *os.Root, names []string) string {
	for _, name := range names {
		// Root refuses a link that leaves it, and so never asks the host a link may name.
		info, err := root.Stat(filepath.FromSlash(name))

		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil || !info.Mode().IsRegular() || info.Size() > ownMost:
			return name + " is a link out of the project, not a plain file or too large, " +
				"so it is not read"
		default:
		}
	}

	return ""
}

// strangeKept is Strange for the folders whose files are named by a hash. An archive may be big.
func strangeKept(root *os.Root) string {
	for _, folder := range []string{".rtly/exec", "vendor/rtly"} {
		entries, err := fs.ReadDir(root.FS(), folder)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}

		if err != nil {
			return folder + " is a link out of the project or not a folder, so it is not read"
		}

		for _, entry := range entries {
			name := folder + "/" + entry.Name()

			info, err := root.Stat(filepath.FromSlash(name))
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}

			if err != nil || !info.Mode().IsRegular() ||
				folder == ".rtly/exec" && info.Size() > ownMost {
				return name + " is a link out of the project, not a plain file or too large, " +
					"so it is not read"
			}
		}
	}

	return ""
}
