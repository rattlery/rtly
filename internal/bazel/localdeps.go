package bazel

import (
	"cmp"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/starlark"
)

// LocalDep is a bazel_dep that a local_path_override takes from a folder.
type LocalDep struct {
	Module, Repo, Folder string
	// Included is true where an included file holds the bazel_dep or the override.
	Included bool
}

// LocalDeps gives those that the files the package ships name.
func LocalDeps(dir string) []LocalDep {
	text := WholeModule(dir)
	folders := starlark.LocalFolders(text)

	if len(folders) == 0 {
		return nil
	}

	used := repoLabels(dir)
	raw, _ := os.ReadFile(filepath.Join(dir, moduleFile)) //nolint:errcheck,gosec // the project
	rootDeps, rootFolders := ReadModule(string(raw)).Deps, starlark.LocalFolders(string(raw))

	var out []LocalDep

	for _, dep := range ReadModule(text).Deps {
		// rattle is the compiler, and an rtly_ module is a locked package.
		if dep.Name == "rattle" || strings.HasPrefix(dep.Name, modulePart) {
			continue
		}

		folder, local := folders[dep.Name]
		repo := cmp.Or(dep.Repo, dep.Name)

		if local && slices.Contains(used, repo) {
			_, inRoot := rootFolders[dep.Name]
			named := func(one Dep) bool { return one.Name == dep.Name }
			out = append(out, LocalDep{
				Module: dep.Name, Repo: repo, Folder: folder,
				Included: !inRoot || !slices.ContainsFunc(rootDeps, named),
			})
		}
	}

	return out
}

// RepoNames is what the hub will serve: the repository names of deps, by MODULE.bazel.
func RepoNames(dir string, deps []manifest.Dep) map[string]string {
	raw, err := os.ReadFile(filepath.Join(dir, moduleFile)) //nolint:gosec // the project
	if err != nil {
		return nil
	}

	file := core.ReadModuleFile(
		string(raw),
		core.Options{StatedNames: true, RepoRules: true, Sources: nil},
	)

	return core.RepoNames(file, repoLabels(dir), deps)
}

// repoLabels names the repositories that the shipped BUILD and .bzl files use.
func repoLabels(dir string) []string {
	files, err := pack.Sources(dir)
	if err != nil {
		return nil
	}

	var out []string

	for _, file := range files {
		name := path.Base(file.Path)
		if !slices.Contains(BuildNames(), name) && !strings.HasSuffix(name, ".bzl") {
			continue
		}

		full := filepath.Join(dir, filepath.FromSlash(file.Path))

		raw, err := os.ReadFile(full) //nolint:gosec // the project
		if err == nil {
			out = append(out, core.LabelRepos(string(raw))...)
		}
	}

	return out
}
