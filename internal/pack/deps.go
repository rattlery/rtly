package pack

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/lock"
)

var ErrDepMissing = errors.New("a dependency in rtly.lock is not installed: run rtly fetch")

// Deps gives what a publish of dir states: the direct rows of rtly.lock, or else stated.
func Deps(dir, self string, stated []manifest.Dep) ([]manifest.Dep, error) {
	return listDeps(dir, self, stated, "")
}

// Known is Deps without the dependencies that have no manifest to name. A lock it cannot read
// leaves stated as it is.
func Known(dir, self string, stated []manifest.Dep) ([]manifest.Dep, error) {
	return listDeps(dir, self, stated, leftOut)
}

// LeftOut names the dependencies that Known leaves out.
func LeftOut(dir string) []string {
	file, err := lock.Read(dir)
	if err != nil {
		return nil
	}

	man := statedIn(dir)

	var out []string

	for _, row := range file.Packages {
		if row.Direct && row.Name != lock.Moved(man.Name) && depHash(dir, &row, man.Deps) == "" {
			out = append(out, row.Name+"@"+row.Version)
		}
	}

	return out
}

// DepNames names what Deps gives, installed or not.
func DepNames(dir string) []string {
	man := statedIn(dir)

	found, err := listDeps(dir, man.Name, man.Deps, noHash)
	if err != nil {
		return nil
	}

	names := make([]string, 0, len(found))
	for _, dep := range found {
		names = append(names, dep.Name)
	}

	return names
}

// StateDeps writes into tree the manifest that core reads the dependencies of dir from.
func StateDeps(dir, tree string) error {
	raw, err := os.ReadFile(filepath.Join(dir, ManifestFile)) //nolint:gosec // the project
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read manifest: %w", err)
	}

	_, err = os.Stat(lock.Path(dir))
	if err == nil {
		raw, err = relisted(dir, raw)
		if err != nil {
			return err
		}
	}

	if raw == nil {
		return nil
	}

	out := filepath.Join(tree, ManifestFile)

	err = os.WriteFile(out, raw, fileMode) //nolint:gosec // a fixed name in our own work folder
	if err != nil {
		return fmt.Errorf("write manifest: %w", err)
	}

	return nil
}

const (
	noHash  = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
	leftOut = "left out"
)

func statedIn(dir string) manifest.Manifest {
	raw, err := os.ReadFile(filepath.Join(dir, ManifestFile)) //nolint:gosec // the project
	if err == nil {
		man, code := Parse(raw)
		if code == "" {
			return man
		}
	}

	// Stands in until rtly init has written one: core reads only the dependencies.
	return manifest.Manifest{
		Name: "local/package", Version: "0.0.0", Description: "local", License: "MIT",
		Keywords: nil, Toolchain: noHash, CacheKey: "", Deps: []manifest.Dep{},
		Files: []manifest.File{{Role: "source", Hash: noHash, Size: 1}},
	}
}

// relisted is the manifest of dir with the dependencies of rtly.lock.
func relisted(dir string, raw []byte) ([]byte, error) {
	man := statedIn(dir)

	found, err := listDeps(dir, man.Name, man.Deps, noHash)
	if err != nil {
		return nil, err
	}

	if len(found) == 0 && raw == nil {
		return nil, nil
	}

	man.Deps = found

	key, code := manifest.CacheKey(man)
	if code != "" {
		return nil, Refused(code, nil)
	}

	man.CacheKey = key

	out, err := manifest.Encode(man)
	if err != nil {
		return nil, fmt.Errorf("manifest refused: %w", err)
	}

	return out, nil
}

// unread is the answer of listDeps for a lock it cannot read.
func unread(stated []manifest.Dep, missing string, err error) ([]manifest.Dep, error) {
	if missing != "" {
		return append([]manifest.Dep{}, stated...), nil
	}

	return nil, fmt.Errorf("lock: %w", err)
}

func listDeps(dir, self string, stated []manifest.Dep, missing string) ([]manifest.Dep, error) {
	_, err := os.Stat(lock.Path(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return append([]manifest.Dep{}, stated...), nil
	}

	file, err := lock.Read(dir)
	if err != nil {
		return unread(stated, missing, err)
	}

	out := []manifest.Dep{}

	for _, row := range file.Packages {
		if !row.Direct || row.Name == lock.Moved(self) {
			continue
		}

		hash := depHash(dir, &row, stated)
		if hash == "" {
			hash = missing
		}

		if hash == leftOut {
			continue
		}

		if hash == "" {
			return nil, fmt.Errorf("%w (%s@%s)", ErrDepMissing, row.Name, row.Version)
		}

		out = append(out, manifest.Dep{Name: row.Name, Version: row.Version, Manifest: hash})
	}

	slices.SortFunc(out, func(a, b manifest.Dep) int { return strings.Compare(a.Name, b.Name) })

	return out, nil
}

// InstalledManifest is where rtly add puts the manifest of a locked package.
func InstalledManifest(dir string, row *lock.Package) string {
	return filepath.Join(
		dir,
		".rtly",
		"pkgs",
		filepath.FromSlash(row.Name),
		row.Version,
		ManifestFile,
	)
}

func depHash(dir string, row *lock.Package, stated []manifest.Dep) string {
	data, err := os.ReadFile(InstalledManifest(dir, row))
	if err == nil {
		return manifest.Hash(data)
	}

	for _, dep := range stated {
		if lock.Moved(dep.Name) == row.Name && dep.Version == row.Version {
			return dep.Manifest
		}
	}

	return ""
}
