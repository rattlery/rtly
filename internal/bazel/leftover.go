package bazel

import (
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/lock"
)

// Leftovers lists the BUILD lines that point into a package which neither MODULE.bazel nor
// rtly.lock still has, by package.
func Leftovers(dir string, file lock.File) map[string][]Use {
	declared := WholeModule(dir)
	out := map[string][]Use{}

	eachBuild(dir, func(path, text string) {
		for number, line := range strings.Split(text, "\n") {
			for _, label := range labelRef.FindAllStringSubmatch(line, -1) {
				name := PackageName(label[2])
				_, locked := file.Find(name)
				owns := func(row lock.Package) bool { return row.ModuleName() == label[2] }

				if name == "" || locked || slices.ContainsFunc(file.Packages, owns) ||
					strings.Contains(declared, strconv.Quote(label[2])) {
					continue
				}

				out[name] = append(out[name], Use{File: path, Line: number + 1, Label: label[1]})
			}
		}
	})

	return out
}
