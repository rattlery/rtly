package main

import (
	"maps"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

// removeLeftovers takes out the deps of packages that a stopped run left in BUILD files,
// and returns the arguments that name something else.
func removeLeftovers(deps env, file lock.File, args []string) []string {
	if !bazel.IsProject(".") {
		return args
	}

	left := bazel.Leftovers(".", file)

	var rest []string

	for _, arg := range args {
		name := leftoverNamed(file, left, arg)
		if name == "" {
			rest = append(rest, arg)

			continue
		}

		dropLeftover(deps, left[name][0].Label)
		delete(left, name)
	}

	return rest
}

func leftoverNamed(file lock.File, left map[string][]bazel.Use, arg string) string {
	spec, err := fetch.ParseSpec(arg)
	if err == nil && len(left[spec.Full()]) > 0 {
		return spec.Full()
	}

	isShort := func(name string) bool {
		_, short := lock.SplitName(name)

		return short == arg
	}

	named := slices.DeleteFunc(slices.Sorted(maps.Keys(left)), func(name string) bool {
		return !isShort(name)
	})
	locked := slices.ContainsFunc(file.Packages, func(row lock.Package) bool {
		return isShort(row.Name)
	})

	if len(named) != 1 || locked {
		return ""
	}

	return named[0]
}

// dropLeftover removes the plain deps of the module that label points into, and names other uses.
func dropLeftover(deps env, label string) {
	module, _, _ := strings.Cut(strings.TrimPrefix(label, "@"), "//")

	dropped, err := claims.DropDeps(".", module)
	sayDropped(deps, dropped, err)

	for _, use := range bazel.Uses(".", module) {
		say.Printf(deps.stdout, "Warning: %s line %d still uses %q: take it out, or bazel fails.\n",
			use.File, use.Line, use.Label)
	}
}

func sayLeftovers(deps env) {
	file, err := lock.Read(".")
	if err != nil || !bazel.IsProject(".") {
		return
	}

	left := bazel.Leftovers(".", file)
	for _, name := range slices.Sorted(maps.Keys(left)) {
		for _, use := range left[name] {
			say.Printf(
				deps.stdout,
				"Warning: %s line %d still uses %q, and rtly.lock has no %s: rtly remove %s takes it out.\n",
				use.File,
				use.Line,
				use.Label,
				name,
				name,
			)
		}
	}
}
