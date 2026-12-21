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
)

type Node struct {
	Name      string
	Version   string
	Deps      []string
	Installed bool
}

type depEntry struct {
	Name string `json:"name"`
}

type Graph struct {
	Nodes map[string]Node
	Roots []string
}

func Load(dir string) (Graph, error) {
	file, err := lock.Read(dir)
	if err != nil {
		return Graph{}, fmt.Errorf("read lock: %w", err)
	}

	cfg, err := config.Load(dir)
	if err != nil {
		return Graph{}, fmt.Errorf("read config: %w", err)
	}

	nodes := make(map[string]Node, len(file.Packages))
	used := map[string]bool{}

	for _, pkg := range file.Packages {
		node := Node{Name: pkg.Name, Version: pkg.Version, Deps: nil, Installed: false}

		deps, ok := manifestDeps(dir, pkg)
		if ok {
			node.Installed = true
			node.Deps = deps
		}

		for _, dep := range node.Deps {
			used[dep] = true
		}

		nodes[pkg.Name] = node
	}

	roots := slices.DeleteFunc(slices.Clone(cfg.Dependencies), func(name string) bool {
		_, found := nodes[name]

		return !found
	})

	if len(cfg.Dependencies) == 0 {
		for name := range nodes {
			if !used[name] {
				roots = append(roots, name)
			}
		}
	}

	slices.Sort(roots)

	return Graph{Nodes: nodes, Roots: roots}, nil
}

func manifestDeps(dir string, pkg lock.Package) ([]string, bool) {
	owner, name, _ := strings.Cut(pkg.Name, "/")
	path := filepath.Join(dir, ".rtly", "pkgs", owner, name, pkg.Version, pack.ManifestFile)

	data, err := os.ReadFile(path) //nolint:gosec // the path is inside the project folder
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

	names := make([]string, 0, len(man.Deps))
	for _, dep := range man.Deps {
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
