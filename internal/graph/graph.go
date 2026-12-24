// Package graph reads the dependency graph of the packages in rtly.lock.
package graph

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/pkgdir"
)

type Node struct {
	Name      string
	Version   string
	Deps      []string
	Installed bool
}

type depEntry struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type Dep struct {
	Name    string
	Version string
}

type Graph struct {
	Nodes map[string]Node
	Roots []string
}

func Load(dir string) (Graph, error) { return loadWithout(dir, "") }

func loadWithout(dir, removed string) (Graph, error) {
	file, err := lock.Read(dir)
	if err != nil {
		return Graph{}, fmt.Errorf("read lock: %w", err)
	}

	return graphOf(dir, file, removed)
}

func graphOf(dir string, file lock.File, removed string) (Graph, error) {
	cfg, err := config.Load(dir)
	if err != nil {
		return Graph{}, fmt.Errorf("read config: %w", err)
	}

	nodes := make(map[string]Node, len(file.Packages))
	used := map[string]bool{}

	for _, pkg := range file.Packages {
		node := Node{Name: pkg.Name, Version: pkg.Version, Deps: nil, Installed: false}

		deps, ok := depNames(dir, &pkg)
		if ok {
			node.Installed = true
			node.Deps = deps
		}

		for _, dep := range node.Deps {
			used[dep] = true
		}

		nodes[pkg.Name] = node
	}

	return Graph{Nodes: nodes, Roots: rootsOf(file, cfg.Dependencies, nodes, used, removed)}, nil
}

func rootsOf(
	file lock.File,
	wanted []string,
	nodes map[string]Node,
	used map[string]bool,
	removed string,
) []string {
	roots := slices.DeleteFunc(slices.Clone(wanted), func(name string) bool {
		_, found := nodes[name]

		return !found
	})

	for i := range file.Packages {
		if file.Packages[i].Direct && !slices.Contains(roots, file.Packages[i].Name) {
			roots = append(roots, file.Packages[i].Name)
		}
	}

	if len(roots) == 0 && wanted == nil {
		for name := range nodes {
			if !used[name] && name != removed {
				roots = append(roots, name)
			}
		}
	}

	slices.Sort(roots)

	return roots
}

func manifestData(dir, full, version string) ([]byte, error) {
	path := filepath.Join(Folder(dir, full, version), pack.ManifestFile)

	return os.ReadFile(path) //nolint:gosec,wrapcheck // the path is inside the project folder
}

// Folder is where a package is installed, which for an rtly before 0.13 was under the short name.
func Folder(dir, full, version string) string {
	pkgs := filepath.Join(dir, ".rtly", "pkgs")
	path := filepath.Join(pkgs, filepath.FromSlash(full), version)
	old := filepath.Join(pkgs, filepath.FromSlash(lock.ShortName(full)), version)

	_, err := os.Stat(path)
	if err == nil {
		return path
	}

	_, err = os.Stat(old)
	if err == nil {
		return old
	}

	return path
}

// License is the licence an installed package states, empty when unknown.
func License(dir, name, version string) string {
	var man struct {
		License string `json:"license"`
	}

	data, err := manifestData(dir, name, version)
	if err != nil || json.Unmarshal(data, &man) != nil {
		return ""
	}

	return man.License
}

func ManifestDeps(dir string, pkg *lock.Package) ([]Dep, bool) {
	data, err := manifestData(dir, pkg.Name, pkg.Version)
	if err != nil {
		return nil, false
	}

	var man struct {
		Deps []depEntry `json:"deps"`
	}

	err = json.Unmarshal(data, &man)
	if err != nil {
		return nil, false
	}

	deps := make([]Dep, 0, len(man.Deps))
	for _, dep := range man.Deps {
		deps = append(deps, Dep{Name: lock.Moved(dep.Name), Version: dep.Version})
	}

	return deps, true
}

func depNames(dir string, pkg *lock.Package) ([]string, bool) {
	deps, ok := ManifestDeps(dir, pkg)
	if !ok {
		return nil, false
	}

	names := make([]string, 0, len(deps))
	for _, dep := range deps {
		names = append(names, dep.Name)
	}

	slices.Sort(names)

	return slices.Compact(names), true
}

func Record(dir, name string) error {
	got, err := Load(dir)
	if err != nil {
		return err
	}

	for _, root := range append(got.Roots, name) {
		err = config.AddDependency(dir, root)
		if err != nil {
			return fmt.Errorf("record %s: %w", root, err)
		}
	}

	return nil
}

func (g Graph) Direct(name string) bool { return slices.Contains(g.Roots, name) }

func (g Graph) Why(target string) []string {
	var lines []string

	for _, root := range g.Roots {
		g.walk(root, target, []string{root}, &lines)
	}

	return lines
}

func (g Graph) Tree() string {
	var lines []string

	for _, root := range g.Roots {
		lines = g.lines(lines, root, "", nil)
	}

	if len(lines) == 0 {
		return ""
	}

	return strings.Join(lines, "\n") + "\n"
}

func (g Graph) label(name string) string {
	node, found := g.Nodes[name]
	if !found {
		return name + " (not in rtly.lock)"
	}

	if !node.Installed {
		return name + " " + node.Version + " (not installed)"
	}

	return name + " " + node.Version
}

func (g Graph) lines(lines []string, name, indent string, path []string) []string {
	text := indent + g.label(name)

	if slices.Contains(path, name) {
		return append(lines, text+" (cycle)")
	}

	lines = append(lines, text)

	for _, dep := range g.Nodes[name].Deps {
		lines = g.lines(lines, dep, indent+"  ", append(slices.Clone(path), name))
	}

	return lines
}

func (g Graph) walk(name, target string, path []string, lines *[]string) {
	if name == target {
		labels := make([]string, len(path))
		for i, step := range path {
			labels[i] = g.label(step)
		}

		*lines = append(*lines, strings.Join(labels, " -> "))

		return
	}

	for _, dep := range g.Nodes[name].Deps {
		if !slices.Contains(path, dep) {
			g.walk(dep, target, append(slices.Clone(path), dep), lines)
		}
	}
}

func (g Graph) reachable() map[string]bool {
	keep := map[string]bool{}

	var mark func(name string)

	mark = func(name string) {
		if keep[name] {
			return
		}

		keep[name] = true

		for _, dep := range g.Nodes[name].Deps {
			mark(dep)
		}
	}

	for _, root := range g.Roots {
		mark(root)
	}

	return keep
}

func KeptWithout(dir, name string) (map[string]bool, error) {
	got, err := Load(dir)
	if err != nil {
		return nil, err
	}

	all := make(map[string]bool, len(got.Nodes))
	whole := true

	for other, node := range got.Nodes {
		all[other] = true
		whole = whole && node.Installed
	}

	if !whole || name == "" {
		return all, nil
	}

	delete(got.Nodes, name)
	got.Roots = slices.DeleteFunc(got.Roots, func(root string) bool { return root == name })

	return got.reachable(), nil
}

func Prune(dir string) ([]string, error) { return Remove(dir, "") }

// Remove is Prune after a removal: the removed package is never kept as a root of its own.
func Remove(dir, removed string) ([]string, error) {
	file, err := lock.Read(dir)
	if err != nil {
		return nil, fmt.Errorf("read lock: %w", err)
	}

	got, err := graphOf(dir, file, removed)
	if err != nil {
		return nil, err
	}

	keep := got.reachable()

	for name := range keep {
		if !got.Nodes[name].Installed {
			return nil, nil
		}
	}

	rest := lock.File{Packages: nil}

	var dropped []string

	for _, pkg := range file.Packages {
		if keep[pkg.Name] {
			rest.Packages = append(rest.Packages, pkg)
		} else {
			dropped = append(dropped, pkg.Name)
		}
	}

	if len(dropped) == 0 {
		return nil, nil
	}

	slices.Sort(dropped)

	return dropped, dropRows(dir, file, rest)
}

// dropRows takes away only the version each dropped row names, and its name folder when that is empty.
func dropRows(dir string, file, rest lock.File) error {
	err := lock.Write(dir, rest)
	if err != nil {
		return fmt.Errorf("write lock: %w", err)
	}

	for _, pkg := range file.Packages {
		if slices.ContainsFunc(rest.Packages, func(kept lock.Package) bool {
			return kept.Name == pkg.Name
		}) {
			continue
		}

		owner, short := lock.SplitName(pkg.Name)

		err = pkgdir.Remove(dir, owner, short, pkg.Version)
		if err != nil {
			return fmt.Errorf("remove files: %w", err)
		}

		folder := filepath.Join(dir, ".rtly", "pkgs", owner, short)
		_ = os.Remove(folder) //nolint:errcheck // not empty
	}

	return nil
}
