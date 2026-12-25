package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
)

const (
	flagDev   = "--dev"
	flagNoDev = "--no-dev"
	flagDepth = "--depth"
	kindDev   = "dev"
)

type devKey struct{}

func withDev(ctx context.Context) context.Context {
	return context.WithValue(ctx, devKey{}, true)
}

func isDev(ctx context.Context) bool { return ctx.Value(devKey{}) != nil }

// markDev keeps dev_dependency in MODULE.bazel in step with how the package was added.
func markDev(ctx context.Context, out io.Writer, res *fetch.Result) error {
	if !bazel.IsProject(".") {
		return nil
	}

	changed, err := bazel.SetDev(".", res.Name, isDev(ctx))
	if err != nil {
		return fmt.Errorf("bazel: %w", err)
	}

	switch {
	case !changed:
	case isDev(ctx):
		say.Printf(out, "%s %s as dev_dependency = True in MODULE.bazel: "+
			"users of your package do not get it.\n", would(ctx, "Marked"), res.Name)
	default:
		verb := "is now"
		if isDry(ctx) {
			verb = "would be"
		}

		say.Printf(
			out,
			"%s %s a normal dependency: users of your package get it.\n",
			res.Name,
			verb,
		)
	}

	if isDev(ctx) {
		sayStillListed(out, res)
	}

	return nil
}

// sayStillListed warns when a library of this project depends on a dev package.
func sayStillListed(out io.Writer, res *fetch.Result) {
	targets := claims.Targets(".")

	for _, reach := range claims.Reaches(".") {
		if !slices.Contains(reach.Repos, res.ModuleName()) {
			continue
		}

		for _, target := range targets {
			if target.Label == reach.Library {
				say.Printf(
					out,
					"Warning: the library %s in %s still depends on %s, and your users "+
						"do not get it: take it out of its deps, or run rtly add %s without --dev.\n",
					target.Label,
					target.File,
					res.Name,
					res.Name,
				)
			}
		}
	}
}

// devOnlyWarnings names each library that needs a package the manifest leaves out as dev only.
func devOnlyWarnings(dir string) []string {
	dev := pack.DevNames(dir)
	if len(dev) == 0 {
		return nil
	}

	file, err := lock.Read(dir)
	if err != nil {
		return nil
	}

	listed := pack.DepNames(dir)
	only := map[string]string{}

	for _, row := range file.Packages {
		if dev[row.Name] && !slices.Contains(listed, row.Name) {
			only[row.ModuleName()] = row.Name
		}
	}

	var out []string

	for _, reach := range claims.Reaches(dir) {
		for _, repo := range reach.Repos {
			if name, found := only[repo]; found {
				out = append(out, reach.Library+" depends on "+name+
					", which is a dev dependency, so publish leaves it out and the re-check would fail: "+
					"run rtly add "+name+" without --dev")
			}
		}
	}

	return out
}

func kindOf(got *graph.Graph, name string) string {
	switch {
	case !got.Direct(name):
		return kindTransitive
	case got.Dev[name]:
		return kindDev
	default:
		return kindDirect
	}
}

type treeFlags struct {
	ignored []string
	depth   int
	noDev   bool
}

func readTreeFlags(args []string) (treeFlags, error) {
	got := treeFlags{ignored: nil, depth: -1, noDev: false}

	for idx := 0; idx < len(args); idx++ {
		name, value, joined := strings.Cut(args[idx], "=")

		switch name {
		case flagNoDev:
			got.noDev = true
		case flagDepth:
			if !joined && idx+1 < len(args) {
				idx++
				value = args[idx]
			}

			depth, err := strconv.Atoi(value)
			if err != nil || depth < 0 {
				return got, usageError("--depth takes a whole number, such as rtly tree --depth 1")
			}

			got.depth = depth
		default:
			got.ignored = append(got.ignored, args[idx])
		}
	}

	return got, nil
}
