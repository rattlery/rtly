package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
			"Next: building needs x86-64 Linux. To publish from CI, cd %s and run rtly init --ci.\n",
			dir,
		)
	default:
		say.Printf(
			deps.stdout,
			"Next: cd %s, run rtly toolchain install and add the line it prints to MODULE.bazel, "+
				"then rtly init --name %s to fill in the toolchain hash.\n",
			dir, name,
		)
	}
}

func newCmd(ctx context.Context, deps env, args []string) error {
	spec, err := fetch.ParseSpec(args[0])
	if err != nil || spec.Version != "" {
		return usageError(
			"new takes owner/name, such as acme/widgets. Usage: rtly new <owner/name>",
		)
	}

	dir := spec.Name

	entries, readErr := os.ReadDir(dir)
	if readErr == nil && len(entries) > 0 {
		return refuse(dir + " " + errExists.Error())
	}

	files := map[string]string{
		"MODULE.bazel": strings.Replace(newModule, "%s", spec.Name, 1),
		"BUILD.bazel":  strings.ReplaceAll(newBuild, "%s", spec.Name),
		"src/lib.rt":   newLib,
		"README.md":    "# " + spec.Name + "\n\n" + newDescription + "\n",
	}

	for name, body := range files {
		err = writeNew(filepath.Join(dir, filepath.FromSlash(name)), body)
		if err != nil {
			return err
		}
	}

	opts := &initman.Options{
		Name: spec.Full(), Version: newVersion, Description: newDescription, License: newLicense,
		Toolchain: "", Host: "", CI: false, Prebuilt: false, Keywords: nil, Notes: nil,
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
		"Created %s with MODULE.bazel, BUILD.bazel, README.md, src/lib.rt and rattlery.json.\n",
		dir,
	)

	printNewNext(deps, opts.Toolchain, dir, spec.Full())

	return nil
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
