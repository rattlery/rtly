package initman

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
)

var ErrDepMissing = errors.New("a dependency in rtly.lock is not installed: run rtly fetch")

type known struct {
	Name        string     `json:"name"`
	Version     string     `json:"version"`
	Description string     `json:"description"`
	License     string     `json:"license"`
	Toolchain   string     `json:"toolchain"`
	Keywords    []string   `json:"keywords"`
	Deps        []knownDep `json:"deps"`
}

type knownDep struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Manifest string `json:"manifest"`
}

func existing(dir string) known {
	var none, out known

	raw, err := os.ReadFile(filepath.Join(dir, pack.ManifestFile)) //nolint:gosec // the project
	if err != nil {
		return none
	}

	err = json.Unmarshal(raw, &out)
	if err != nil {
		return none
	}

	return out
}

func depsOf(dir, self string) ([]manifest.Dep, error) {
	old := existing(dir).Deps
	deps := []manifest.Dep{}

	_, err := os.Stat(lock.Path(dir))
	if errors.Is(err, fs.ErrNotExist) {
		for _, dep := range old {
			deps = append(deps, manifest.Dep(dep))
		}

		return deps, nil
	}

	file, err := lock.Read(dir)
	if err != nil {
		return nil, fmt.Errorf("lock: %w", err)
	}

	for _, row := range file.Packages {
		if !row.Direct || row.Name == self {
			continue
		}

		hash, err := depHash(dir, &row, old)
		if err != nil {
			return nil, err
		}

		deps = append(deps, manifest.Dep{Name: row.Name, Version: row.Version, Manifest: hash})
	}

	slices.SortFunc(deps, func(a, b manifest.Dep) int { return strings.Compare(a.Name, b.Name) })

	return deps, nil
}

func depHash(dir string, row *lock.Package, old []knownDep) (string, error) {
	owner, name, _ := strings.Cut(row.Name, "/")
	path := filepath.Join(dir, ".rtly", "pkgs", owner, name, row.Version, pack.ManifestFile)

	data, err := os.ReadFile(path) //nolint:gosec // the path is inside the project folder
	if err == nil {
		return manifest.Hash(data), nil
	}

	for _, dep := range old {
		if dep.Name == row.Name && dep.Version == row.Version {
			return dep.Manifest, nil
		}
	}

	return "", fmt.Errorf("%w (%s@%s)", ErrDepMissing, row.Name, row.Version)
}
