package initman

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/pack"
)

var ErrDepMissing = pack.ErrDepMissing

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

func depsOf(
	dir, self string,
	resolve func(string, string, []manifest.Dep) ([]manifest.Dep, error),
) ([]manifest.Dep, error) {
	old := existing(dir).Deps
	stated := make([]manifest.Dep, 0, len(old))

	for _, dep := range old {
		stated = append(stated, manifest.Dep(dep))
	}

	return resolve(dir, self, stated)
}
