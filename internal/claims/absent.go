package claims

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/bazel"
)

const absentShown = 3

var ownLabel = regexp.MustCompile(`["']//([A-Za-z0-9_.+/-]*)(?::([^"'\n]*))?["']`)

// AbsentPackages says which packages of its own the BUILD files of dir's project load or name
// that have no BUILD file there.
func AbsentPackages(dir string) []string {
	root, err := core.Workspace(dir)
	if err != nil {
		root = dir
	}

	var out []string

	seen := map[string]bool{}

	for _, name := range bazel.BuildFiles(root) {
		for _, pkg := range labelled(filepath.Join(root, filepath.FromSlash(name))) {
			if seen[pkg] || holdsBuildFile(filepath.Join(root, filepath.FromSlash(pkg))) {
				continue
			}

			seen[pkg] = true
			out = append(out, strconv.Quote(name)+" names //"+pkg+
				", which is not a package in this folder")
		}
	}

	if len(out) > absentShown {
		out = append(out[:absentShown], "and "+strconv.Itoa(len(out)-absentShown)+" more like it")
	}

	return out
}

// labelled lists the packages of this workspace that a BUILD file names.
func labelled(file string) []string {
	raw, err := os.ReadFile(file) //nolint:gosec // the project
	if err != nil {
		return nil
	}

	var out []string

	for _, found := range ownLabel.FindAllStringSubmatch(
		starlarkComment.ReplaceAllString(string(raw), ""), -1,
	) {
		pkg, target := found[1], found[2]
		if strings.Contains(pkg, "...") || pkg == "" && target == "" || notAPackage(pkg, target) {
			continue
		}

		out = append(out, pkg)
	}

	return out
}

// notAPackage tells Bazel's own words for who may see a target or what a setting is.
func notAPackage(pkg, target string) bool {
	return target == "__pkg__" || target == "__subpackages__" || slices.Contains(
		[]string{"visibility", "conditions", "command_line_option", "external"}, pkg,
	)
}

func holdsBuildFile(dir string) bool {
	entries, err := os.ReadDir(dir)

	return err == nil && slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
		return !entry.IsDir() && slices.Contains(bazel.BuildNames(), entry.Name())
	})
}
