package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/say"
)

const (
	newVersion     = "0.1.0"
	newLicense     = "Apache-2.0"
	newDescription = "A Rattle library."
	newDirPerm     = 0o750
	newFilePerm    = 0o600
	placeholder    = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
)

const newModule = `module(name = "%s", version = "0.1.0")

bazel_dep(name = "rattle")
`

const newBuild = `load("@rattle//bazel:rules.bzl", "rattle_library", "rattle_test")

rattle_library(
    name = "%s",
    deps = ["@rattle//library/std"],
)

rattle_test(
    name = "%s_test",
    size = "small",
    crate = ":%s",
)
`

const newLib = `#![dialect(Rust)]

pub fn is_even(n: u32) -> bool {
    n % 2 == 0
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn even_and_odd() {
        assert!(is_even(2));
        assert!(!is_even(3));
    }
}
`

const (
	flagNoAgents = "--no-agents"
	newArgs      = 2
)

const newAgents = `# %s

A Rattle package, published on Rattlery with rtly.
Code is in src/lib.rt and rattlery.json describes the package.
Building, proving and publishing need x86-64 Linux.

## Commands

    rtly toolchain install     # once, to get the Rattle toolchain
    bazel build //...          # build
    bazel test //...           # test
    rtly claims                # run the proofs and print what publish would claim
    rtly add owner/name        # add a dependency, then name its target in BUILD.bazel

To run bazel yourself, add the line that rtly toolchain install prints to MODULE.bazel.

## Publish

Set the version in MODULE.bazel, then:

    rtly init                  # update rattlery.json
    rtly publish

rtly init --ci sets up publishing from CI.
Publishing is public and a version cannot be replaced, so ask the owner first.
`

func refuse(msg string) error {
	return fetch.Fail(fetch.ErrRefused, msg) //nolint:wrapcheck // worded here
}

var errExists = errors.New("already exists and is not empty")

func printNewNext(deps env, toolchain, dir, name string) {
	switch {
	case toolchain != placeholder:
	case !deps.canPublish:
		say.Printf(
			deps.stdout,
			"Next: building needs x86-64 Linux. To publish from CI, push %s to GitHub or GitLab, "+
				"then run rtly init --ci in it.\n",
			dir,
		)
	default:
		say.Printf(
			deps.stdout,
			"Next: cd %s, run rtly toolchain install, then rtly init --name %s to fill in the "+
				"toolchain hash. To run bazel yourself, add the line the install prints to MODULE.bazel.\n",
			dir, name,
		)
	}
}

func newCmd(ctx context.Context, deps env, args []string) error {
	rest := withoutFlag(args, flagNoAgents)
	if len(rest) != 1 {
		return newUsage()
	}

	spec, err := fetch.ParseSpec(rest[0])
	if err != nil || spec.Version != "" {
		return newUsage()
	}

	dir := spec.Name

	entries, readErr := os.ReadDir(dir)
	if readErr == nil && len(entries) > 0 {
		return refuse(dir + " " + errExists.Error())
	}

	files := map[string]string{
		moduleFile:    strings.Replace(newModule, "%s", spec.Name, 1),
		"BUILD.bazel": strings.ReplaceAll(newBuild, "%s", spec.Name),
		"src/lib.rt":  newLib,
		"README.md":   "# " + spec.Name + "\n\n" + newDescription + "\n",
	}
	listed := addAgents(files, spec.Full(), args)

	for name, body := range files {
		err = writeNew(filepath.Join(dir, filepath.FromSlash(name)), body)
		if err != nil {
			return err
		}
	}

	opts := &initman.Options{
		Name: spec.Full(), Version: newVersion, Description: newDescription, License: newLicense,
		Toolchain: "", Host: "", CI: false, Prebuilt: false, Keywords: nil, Notes: nil, Newest: nil,
	}

	opts.Toolchain, err = claims.Toolchain(dir)
	if err != nil {
		opts.Toolchain = placeholder
	}

	_, err = initman.Write(ctx, dir, opts)
	if err != nil {
		return err //nolint:wrapcheck // worded by initman
	}

	say.Printf(
		deps.stdout,
		"Created %s with MODULE.bazel, BUILD.bazel, %s, src/lib.rt and rattlery.json.\n",
		dir, listed,
	)

	printNewNext(deps, opts.Toolchain, dir, spec.Full())

	return nil
}

func newUsage() error {
	return usageError(
		"new takes owner/name, such as acme/widgets. Usage: rtly new <owner/name> [--no-agents]",
	)
}

func withoutFlag(args []string, flag string) []string {
	return slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == flag })
}

func addAgents(files map[string]string, name string, args []string) string {
	if slices.Contains(args, flagNoAgents) {
		return "README.md"
	}

	files["AGENTS.md"] = strings.Replace(newAgents, "%s", name, 1)

	return "README.md, AGENTS.md"
}

func writeNew(path, body string) error {
	err := os.MkdirAll(filepath.Dir(path), newDirPerm)
	if err != nil {
		return refuse(err.Error())
	}

	err = os.WriteFile(path, []byte(body), newFilePerm)
	if err != nil {
		return refuse(err.Error())
	}

	return nil
}
