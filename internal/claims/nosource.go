package claims

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	core "github.com/rattlery/core/claims"
)

const (
	sourceExt  = ".rattle"
	hashPrefix = "sha256:"
	hashShown  = 16
)

func HasSource(dir string) bool {
	if HasLibrary(dir) {
		return true
	}

	var found bool

	//nolint:errcheck // an unreadable folder holds no source
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil || found:
			return filepath.SkipAll
		case entry.IsDir() && path != dir && skipped(entry.Name()):
			return filepath.SkipDir
		case !entry.IsDir() && strings.HasSuffix(entry.Name(), sourceExt):
			found = true
		default:
		}

		return nil
	})

	return found
}

func Empty(hash string) ([]byte, error) {
	if len(hash) < len(hashPrefix)+hashShown || !strings.HasPrefix(hash, hashPrefix) {
		return nil, fmt.Errorf("%w: toolchain hash %q", ErrBad, hash)
	}

	out, err := json.Marshal(core.Claims{
		Rattlec:         "rattle " + hash[:len(hashPrefix)+hashShown],
		CompilerHash:    hash,
		Properties:      []core.Property{},
		UnprovedModules: []string{},
		Axioms:          0,
		Holes:           0,
		ContractShare:   0,
	})
	if err != nil {
		return nil, fmt.Errorf("encode claims: %w", err)
	}

	return out, nil
}
