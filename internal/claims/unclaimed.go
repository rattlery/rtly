package claims

import (
	"io/fs"
	"path/filepath"
	"strings"

	core "github.com/rattlery/core/claims"
)

// Unclaimed says why a project that looks like it has proofs will claim none, or is empty.
func Unclaimed(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil || isToolchain(abs) || HasSource(abs) {
		return ""
	}

	const none = "no proofs will be claimed, "

	found, err := layoutOf(abs)
	if err == nil {
		for _, folder := range found.claimed {
			_, planErr := core.Bazel(filepath.Join(abs, filepath.FromSlash(folder)))
			if planErr != nil {
				return none + "since rtly cannot read " + advice(folder, planErr).Error()
			}
		}
	}

	if hasCode(abs) {
		if len(found.claimed) == 0 && len(found.nested) > 0 {
			return none + "since each of these folders has a MODULE.bazel of its own, so it is " +
				"a separate package: " + strings.Join(found.nested, ", ") + ". Run rtly init in each"
		}

		return none + "although the project has .rt or .rs files: no BUILD file declares a " +
			"rattle_library that rtly can claim"
	}

	return ""
}

func hasCode(dir string) bool {
	var found bool

	//nolint:errcheck // an unreadable folder holds no source
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil || found:
			return filepath.SkipAll
		case entry.IsDir() && path != dir && skipped(entry.Name()):
			return filepath.SkipDir
		case !entry.IsDir() && (strings.HasSuffix(path, ".rt") || strings.HasSuffix(path, ".rs")):
			found = true
		default:
		}

		return nil
	})

	return found
}

func namesLibrary(dir string) bool {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return false
	}

	found, err := layoutOf(abs)

	return err == nil && len(found.claimed) > 0
}
