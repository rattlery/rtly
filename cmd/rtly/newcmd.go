package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/swap"
	"github.com/rattlery/rtly/internal/toolchain"
)

const (
	newVersion     = "0.1.0"
	newLicense     = "Apache-2.0"
	newDescription = "A Rattle library."
	newDirPerm     = swap.DirPerm
	newFilePerm    = swap.FilePerm
	placeholder    = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
)

// Bazel finds rattle only through this override, and rtly toolchain install makes the link.
const newModule = `module(name = "%s", version = "0.1.0")

# After cloning, run rtly fetch: it links the Rattle toolchain at .rtly/rattle, which is not in git.
bazel_dep(name = "rattle")
local_path_override(module_name = "rattle", path = ".rtly/rattle")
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

pub fn low_half(x: u32) -> u32
    ensures { result ≤ 65535 }
{
    x % 65536
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn keeps_the_low_half() {
        assert!(low_half(65537) == 1);
    }
}
`

const newProofs = `from RattleGenerated.Prelude use ThisTarget
mod proofs ⦃this_target : ThisTarget⦄ where
pub from Rattle.core.specs.Lemmas.Auto use auto as default_tactic
`

const newBinBuild = `load("@rattle//bazel:rules.bzl", "rattle_binary")

rattle_binary(
    name = "%s",
    deps = ["@rattle//library/std"],
)
`

const newMain = `#![dialect(Rust)]

fn low_half(x: u32) -> u32
    ensures { result ≤ 65535 }
{
    x % 65536
}

fn main() {
    let name = std::env::args().nth(1).unwrap_or_else(|| String::from("world"));
    println!("Hello, {name}! The low half of 70000 is {}, proved to fit in 16 bits.", low_half(70000));
}
`

const newIgnore = "bazel-*\n.rtly/\n"

const (
	bazelRC = ".bazelrc"
	// Without this Bazel only names a log file for a failed test.
	newRC = "test --test_output=errors\n"
)

const needsLinux = "Building needs x86-64 Linux: a CI runner on Linux can do it."

const firstBuild = "The first build can take about 15 minutes and 17 GB of disk, depending on " +
	"the machine. Later builds are much quicker."

var appName = regexp.MustCompile(`^[a-z]([a-z0-9_-]*[a-z0-9])?$`)

const (
	flagNoAgents = "--no-agents"
	newArgs      = 5
)

const newAgents = `# %s

A Rattle package, published on Rattlery with rtly.
Code is in src/lib.rt, proofs in proofs/Lib.antt, and rattlery.json describes the package.
Building, proving and publishing need x86-64 Linux.

## Commands

    rtly claims                # run the proofs and print what publish would claim
    rtly add github.com/owner/name        # add a dependency

rtly publish and rtly claims fetch the Rattle toolchain when none is there.

Before running bazel yourself on x86-64 Linux, run rtly toolchain install, which links the
toolchain where MODULE.bazel looks for it. Then:

    bazel build //...          # build
    bazel test //...           # test

## Publish

For a new release:

    rtly bump patch            # raise the version: patch, minor or major
    rtly init                  # update rattlery.json
    rtly publish --dry-run     # see what would go out
    rtly publish

rtly init --ci sets up publishing from CI.
Publishing is public and a version cannot be replaced, so ask the owner first.
`

func refuse(msg string) error {
	return fetch.Fail(fetch.ErrRefused, msg) //nolint:wrapcheck // worded here
}

var errExists = errors.New("already exists and is not empty")

func printNewNext(deps env, compiler, dir, name, licence string) {
	say.Printf(
		deps.stdout,
		"Chose licence %s and description %q: change \"license\" and \"description\" in %s.\n",
		licence,
		newDescription,
		filepath.Join(dir, pack.ManifestFile),
	)

	say.Printf(deps.stdout, "The licence is only named there: add a LICENSE file yourself.\n")

	if warning := initman.Unpublishable(name); warning != "" {
		warn(deps, []string{warning})
	}

	if !deps.canPublish {
		say.Printf(
			deps.stdout,
			"Next: building needs x86-64 Linux. To publish from CI, push %s to GitHub or GitLab, "+
				"then run rtly init --ci in it. "+
				"See rtly publish --dry-run, and for later releases rtly bump.\n",
			dir,
		)

		return
	}

	var steps []string
	if compiler == placeholder {
		steps = append(steps, "rtly init")
	}

	sayNewSteps(deps, dir, "", append(steps, "bazel test //...", "rtly publish --dry-run")...)
	say.Printf(deps.stdout, "\nFor later releases, start with rtly bump.\n")
}

// sayNewSteps lists what to run in dir up to a first build, after the step named first.
func sayNewSteps(deps env, dir, first string, steps ...string) {
	err := claims.MissingBuildTools(lookBuildTool)
	if err != nil {
		say.Printf(deps.stdout, "Before building: %v.\n", err)
	}

	if !linkNew(deps, dir) {
		steps = append([]string{installToolchain}, steps...)
	}

	if first != "" {
		steps = append([]string{first}, steps...)
	}

	say.Printf(deps.stdout, "Next:\n  cd %s\n  %s\n%s\n",
		dir, strings.Join(steps, "\n  "), firstBuild)
}

// linkNew makes the link a new project builds through, when a toolchain is already here.
func linkNew(deps env, dir string) bool {
	root, err := toolchain.DefaultRoot()
	if err != nil {
		return false
	}

	pin := pinnedHere(root)

	workspace := workspaceFor(root, pin)
	if workspace == "" {
		return false
	}

	_, err = claims.UseToolchain(dir, root, workspace, pin)
	if err != nil {
		warn(deps, []string{err.Error()})

		return false
	}

	say.Printf(deps.stdout, "Linked %s to the installed Rattle toolchain.\n",
		filepath.Join(dir, claims.Link))

	return true
}

func newName(ctx context.Context, typed string) (fetch.Spec, error) {
	err := typedInFull(ctx, ".", typed)
	if err != nil {
		return fetch.Spec{Owner: "", Name: "", Version: ""}, err
	}

	spec, err := fetch.ParseSpec(typed)
	if err != nil || spec.Version != "" {
		return spec, newUsage()
	}

	return spec, nil
}

func newToolchain(dir string) string {
	name, err := claims.Toolchain(dir)
	if err != nil {
		return placeholder
	}

	return name
}

func newOptions(dir, full, licence string) *initman.Options {
	return &initman.Options{
		Name:        full,
		Version:     newVersion,
		Description: newDescription,
		License:     licence,
		Toolchain: newToolchain(
			dir,
		),
		Host:     "",
		CI:       false,
		Prebuilt: false,
		Keywords: nil,
		Notes:    nil,
		Newest:   nil,
	}
}

func newCmd(ctx context.Context, deps env, args []string) error {
	licence := ""

	rest, ok := valueFlags(
		withoutFlag(withoutFlag(args, flagNoAgents), flagBin),
		map[string]*string{flagLicense: &licence},
	)
	if !ok || len(rest) != 1 {
		return newUsage()
	}

	if !strings.ContainsAny(rest[0], "/.") {
		return newApp(deps, args, strings.ToLower(rest[0]), licence)
	}

	if slices.Contains(args, flagBin) {
		return errBinName()
	}

	spec, err := newName(ctx, fetch.FromAddress(strings.ToLower(rest[0])))
	if err != nil {
		return err
	}

	dir := spec.Name

	sayEmptyLicence(deps, args, licence)

	licence, err = licenceFor(deps, dir, licence)
	if err != nil {
		return err
	}

	full := spec.Full()
	files := newFiles(spec.Name)
	listed := addAgents(files, full, args)
	files["README.md"] += "\nAdd it to a Bazel project:\n\n    rtly add " + full + "\n" +
		"\nTo work on it, run rtly fetch after cloning, then bazel test //... on x86-64 Linux.\n"

	err = writeFiles(dir, files)
	if err != nil {
		return err
	}

	opts := newOptions(dir, full, licence)

	_, err = initman.Write(ctx, dir, opts)
	if err != nil {
		return err //nolint:wrapcheck // worded by initman
	}

	say.Printf(
		deps.stdout,
		"Created %s with MODULE.bazel, BUILD.bazel, %s, src/lib.rt, proofs/Lib.antt, "+
			".bazelrc, .bazelignore, .bazelversion, .gitignore and rattlery.json.\n",
		dir, listed,
	)

	printNewNext(deps, opts.Toolchain, dir, full, licence)

	return nil
}

func errBinName() error {
	return usageError(
		flagBin + " makes a program of your own, which takes a plain name such as myapp",
	)
}

func newFiles(name string) map[string]string {
	return map[string]string{
		moduleFile:        strings.Replace(newModule, "%s", name, 1),
		"BUILD.bazel":     strings.ReplaceAll(newBuild, "%s", name),
		"src/lib.rt":      newLib,
		"proofs/Lib.antt": newProofs,
		".gitignore":      newIgnore,
		bazel.IgnoreFile:  filepath.Dir(packagesDir) + "\n",
		".bazelversion":   claims.BazelVersion + "\n",
		bazelRC:           newRC,
		"README.md":       "# " + name + "\n\n" + newDescription + "\n",
	}
}

// newApp makes a project that uses packages and is not meant to be published.
func newApp(deps env, args []string, name, licence string) error {
	if !appName.MatchString(name) {
		return newUsage()
	}

	err := freeFolder(name)
	if err != nil {
		return err
	}

	if licence != "" || slices.Contains(args, flagLicense) {
		warn(deps, []string{flagLicense + " is for a package to publish, so it was ignored"})
	}

	files := newFiles(name)
	delete(files, "README.md")
	files[bazelRC] += strings.Join(bazel.RegistryLines(), "\n") + "\n"

	source, program := "src/lib.rt", slices.Contains(args, flagBin)

	if program {
		delete(files, source)
		source = "src/main.rt"
		files[source] = newMain
		// Rattle takes no dash in a crate name.
		crate := strings.ReplaceAll(name, "-", "_")
		files["BUILD.bazel"] = strings.Replace(newBinBuild, "%s", crate, 1)
	}

	err = writeFiles(name, files)
	if err != nil {
		return err
	}

	say.Printf(
		deps.stdout,
		"Created %s with MODULE.bazel, BUILD.bazel, %s, proofs/Lib.antt, "+
			".bazelrc, .bazelignore, .bazelversion and .gitignore.\n",
		name, source,
	)

	if program {
		sayProgramSteps(deps, name)

		return nil
	}

	const addOne = "rtly add github.com/rattlery/json"

	if deps.canPublish {
		sayNewSteps(deps, name, addOne, "bazel test //...")
	} else {
		say.Printf(deps.stdout, "%s\nNext:\n  cd %s\n  %s\n", needsLinux, name, addOne)
	}

	return nil
}

func sayProgramSteps(deps env, name string) {
	if !deps.canPublish {
		say.Printf(
			deps.stdout,
			"Running it needs x86-64 Linux with AVX2. Here you can edit it and "+
				"add packages with rtly add. On such a machine or VM, run rtly run in a copy of %s.\n",
			name,
		)

		return
	}

	err := claims.MissingBuildTools(lookBuildTool)
	if err != nil {
		say.Printf(deps.stdout, "Before building: %v.\n", err)
	}

	linkNew(deps, name)
	say.Printf(deps.stdout, "Next:\n  cd %s\n  rtly run\n%s\n", name, firstBuild)
}

func writeFiles(dir string, files map[string]string) error {
	for name, body := range files {
		err := writeNew(filepath.Join(dir, filepath.FromSlash(name)), body)
		if err != nil {
			return err
		}
	}

	return nil
}

func newUsage() error {
	return usageError(
		"new takes a plain name such as myapp, or github.com/owner/name or gitlab.com/group/name " +
			"for a package to publish. " +
			"Usage: rtly new <name | github.com/owner/name> [--bin] [--license L] [--no-agents]",
	)
}

func freeFolder(dir string) error {
	entries, err := os.ReadDir(dir)
	if err == nil && len(entries) > 0 {
		return refuse(dir + " " + errExists.Error())
	}

	return nil
}

// licenceFor checks before any file is written, so a typo leaves no half-made folder.
func licenceFor(deps env, dir, licence string) (string, error) {
	err := freeFolder(dir)
	if err != nil {
		return "", err
	}

	if licence == "" && canAsk(deps) {
		licence = askLicence(deps.stdin, deps.stdout)
	}

	if licence == "" {
		return newLicense, nil
	}

	_, code := manifest.CacheKey(manifest.Manifest{
		Name: "acme/probe", Version: newVersion, Description: newDescription, License: licence,
		Toolchain: placeholder, CacheKey: "", Keywords: nil, Deps: nil,
		Files: []manifest.File{{Role: "source", Hash: placeholder, Size: 1}},
	})
	if code == manifest.CodeLicense {
		return "", pack.RefusedFlag(flagLicense, code) //nolint:wrapcheck // worded by pack
	}

	return licence, nil
}

func sayEmptyLicence(deps env, args []string, licence string) {
	if licence == "" && slices.Contains(args, flagLicense) {
		warn(deps, []string{flagLicense + " is empty, so it was ignored"})
	}
}

func askLicence(stdin io.Reader, out io.Writer) string {
	say.Printf(out, "Licence (SPDX) [%s]: ", newLicense)

	//nolint:errcheck // no answer keeps the preselected licence
	line, _ := bufio.NewReader(stdin).ReadString('\n')

	return strings.TrimSpace(line)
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
