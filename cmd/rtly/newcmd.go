package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/agent"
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

const newModule = `module(name = "%s", version = "0.1.0")
` + bazel.RattleModule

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

const newBinBuild = `load("@rattle//bazel:rules.bzl", "rattle_binary", "rattle_test")

rattle_binary(
    name = "%s",
    deps = ["@rattle//library/std"],
)

rattle_test(
    name = "%s_test",
    size = "small",
    crate = ":%s",
)
`

const newMain = `#![dialect(Rust)]

// Proved before the program is built: low_half never returns more than 65535, whatever x is.
fn low_half(x: u32) -> u32
    ensures { result ≤ 65535 }
{
    x % 65536
}

fn main() {
    let name = std::env::args().nth(1).unwrap_or_else(|| String::from("world"));
    println!("Hello, {name}! The low half of 70000 is {}, proved to fit in 16 bits.", low_half(70000));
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

const bazelRC = ".bazelrc"

const needsLinux = "Building needs x86-64 Linux: a CI runner on Linux can do it."

const bazelNote = "It builds with Bazel, and BUILD.bazel is the file you edit: its targets and their deps."

// sayWhatWorksHere comes first, so nobody learns only afterwards that this system cannot build.
func sayWhatWorksHere(deps env) {
	if !deps.canPublish {
		say.Printf(deps.stdout, "Here you can write code and add packages. %s\n", needsLinux)
	}
}

const firstBuild = "The first build can take several minutes and 17 GB of disk, depending on " +
	"the machine. Later builds are much quicker."

var appName = regexp.MustCompile(`^[a-z]([a-z0-9_-]*[a-z0-9])?$`)

const (
	flagNoAgents = "--no-agents"
	agentsFile   = "AGENTS.md"
	newArgs      = 5
	srcLib       = "src/lib.rt"
	srcMain      = "src/main.rt"
)

//nolint:lll // the text of a user's file, one sentence a line
const newAgents = `# %s

A Rattle package, managed with rtly, the Rattle package manager, and published on Rattlery, the Rattle package registry: https://rattlery.dev
Code is in src/lib.rt, proofs in proofs/Lib.antt, and rattlery.json describes the package.
Building, proving and publishing need x86-64 Linux. A CI runner will do.
If rtly is missing, https://rattlery.dev/install.md says how to install it.

## Commands

    rtly search json           # look for a package before writing it yourself
    rtly claims                # run the proofs and print what publish would claim
    rtly add github.com/owner/name        # add a dependency

rtly add writes the dependency into BUILD.bazel itself when there is one target and one library
to pick. Otherwise it prints the line to add to the deps of your target.

rtly publish and rtly claims need a Rattle compiler. When rtly says there is none, ask the user, then run the command they picked.

Before running bazel yourself on x86-64 Linux, run rtly toolchain install, which links the
toolchain where MODULE.bazel looks for it. With your own compiler, set RATTLE_HOME instead. Then:

    bazel build //...          # build
    rtly test                  # test, or plainly: bazel test //...

## Publish

Publishing is public and a version cannot be replaced, so ask the owner first.

    rtly init                  # update rattlery.json
    rtly init --ci             # write the GitHub workflow that proves and publishes
    rtly publish --dry-run     # see what would go out

Commit, then push the tag that rtly init --ci names. On x86-64 Linux, rtly publish does it directly.
For a later release run rtly bump patch (or minor, major) first.
Full guide: https://rattlery.dev/guides/publish.md
`

//nolint:lll // the text of a user's file
const newAppAgents = `# %s

A Rattle project. Its packages come from Rattlery (https://rattlery.dev) through rtly, the Rattle package manager.
Code is in src/lib.rt, proofs in proofs/Lib.antt. After the first rtly add, rtly.toml lists the packages and rtly.lock pins them.
Building and proving need x86-64 Linux. A CI runner will do.
If rtly is missing, https://rattlery.dev/install.md says how to install it.

## Commands

    rtly search json           # look for a package before writing it yourself
    rtly add github.com/owner/name
    rtly fetch                 # install what rtly.lock lists, after a clone
    rtly toolchain install     # once, on x86-64 Linux, before bazel. Own compiler: set RATTLE_HOME instead
    bazel build //...
    rtly test                  # or plainly: bazel test //...

## Share a library from this project

Once it is published on Rattlery, other projects can add it with rtly add.
Publishing is public and a version cannot be replaced, so ask the owner first.
It needs a GitHub repository, set as the git remote, and a LICENSE file. Then:

    rtly init --description "What it does" --license MIT    # writes rattlery.json, use the project's own licence
    rtly init --ci             # writes the GitHub workflow that proves and publishes
    rtly publish --dry-run     # see what would go out

Commit, then push the tag that rtly init --ci names. Guide: https://rattlery.dev/guides/publish.md
`

//nolint:lll // the text of a user's file
const newProgramAgents = `# %s

A Rattle program. Its packages come from Rattlery (https://rattlery.dev) through rtly, the Rattle package manager.
Code is in src/main.rt, proofs in proofs/Lib.antt. After the first rtly add, rtly.toml lists the packages and rtly.lock pins them.
Building, proving and running need x86-64 Linux with AVX2. A CI runner will do.
If rtly is missing, https://rattlery.dev/install.md says how to install it.

## Commands

    rtly run                   # build the program and run it
    rtly run -- args           # the same, with arguments for the program
    rtly build                 # build it without running it
    rtly test                  # test, or plainly: bazel test //...
    rtly search json           # look for a package before writing it yourself
    rtly add github.com/owner/name
    rtly fetch                 # install what rtly.lock lists, after a clone
    rtly toolchain install     # once, on x86-64 Linux, before bazel. Own compiler: set RATTLE_HOME instead

## Publish

Publishing is public and a version cannot be replaced, so ask the owner first.
It needs a GitHub repository, set as the git remote, and a LICENSE file. Then:

    rtly init --description "What it does" --license MIT    # writes rattlery.json, use the project's own licence
    rtly init --ci             # writes the GitHub workflow that proves and publishes
    rtly publish --dry-run     # see what would go out

Commit, then push the tag that rtly init --ci names. Guide: https://rattlery.dev/guides/publish.md
`

func refuse(msg string) error {
	return fetch.Fail(fetch.ErrRefused, msg) //nolint:wrapcheck // worded here
}

var errExists = errors.New("already exists and is not empty")

func printNewNext(deps env, compiler, dir, name, licence string) {
	say.Printf(
		deps.stdout,
		"Chose licence %s and description %q: to change them, run "+
			"rtly init%s --license <SPDX id> --description \"what it does\".\n",
		licence,
		newDescription,
		trailingFolder(dir),
	)

	say.Printf(deps.stdout, "The licence is only named there: add a LICENSE file yourself.\n")

	if warning := initman.Unpublishable(name); warning != "" {
		warn(deps, []string{warning})
	}

	if !deps.canPublish {
		say.Printf(
			deps.stdout,
			"Next: to publish from CI, push %s to GitHub or GitLab, "+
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

	sayNewSteps(deps, dir, "", append(steps, "rtly test", "rtly publish --dry-run")...)
	say.Printf(deps.stdout, "\nFor later releases, start with rtly bump.\n")
}

// sayNewSteps lists what to run in dir up to a first build, after the step named first.
func sayNewSteps(deps env, dir, first string, steps ...string) {
	err := claims.MissingBuildTools(lookBuildTool)
	if err != nil {
		say.Printf(deps.stdout, "Before building: %v.\n", err)
	}

	switch linked := linkNew(deps, dir); {
	case agent.LocalCompiler():
		if claims.OwnRattle() == "" {
			say.Printf(deps.stdout, "Before building, %s.\n", claims.SetOwn)
		}
	case !linked && (allowedHere() || !agent.AI(os.Getenv)):
		steps = append([]string{installToolchain}, steps...)
	default:
	}

	if first != "" {
		steps = append([]string{first}, steps...)
	}

	say.Printf(deps.stdout, "Next:\n  cd %s\n  %s\n", dir, strings.Join(steps, "\n  "))

	if !standardKept() {
		sayLongBuild(deps.stdout)
		sayOfferStd(deps.stdout, dir)
	}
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

	say.Printf(deps.stdout, "Linked %s to %s.\n", filepath.Join(dir, claims.Link), linkedTo())

	return true
}

func newName(ctx context.Context, typed string) (fetch.Spec, error) {
	err := typedInFull(ctx, ".", typed)
	if err != nil {
		return fetch.Spec{Owner: "", Name: "", Version: ""},
			usageError(strings.Replace(err.Error(), "type it in full",
				"a project name has no slash. For a package to publish, type it in full", 1))
	}

	spec, err := fetch.ParseSpec(typed)
	if err != nil && (strings.HasPrefix(typed, ".") || strings.HasPrefix(typed, "/")) {
		return spec, usageError(fmt.Sprintf(
			"%q has a slash, which a project name cannot hold. Try a name such as myapp", typed))
	}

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
		Released: nil,
	}
}

//nolint:funlen // one case per branch, read in one place
func newCmd(
	ctx context.Context,
	deps env,
	args []string,
) error {
	licence := ""

	rest, ok := valueFlags(
		withoutFlag(withoutFlag(args, flagNoAgents), flagBin),
		map[string]*string{flagLicense: &licence},
	)
	if !ok || len(rest) != 1 {
		return newUsage()
	}

	if !strings.Contains(rest[0], "/") {
		return newApp(ctx, deps, args, rest[0], licence)
	}

	if slices.Contains(args, flagBin) {
		return errBinName(rest[0])
	}

	spec, err := newName(ctx, fetch.FromAddress(strings.ToLower(rest[0])))
	if err != nil {
		return err
	}

	sayLowered(deps, rest[0], strings.ToLower(rest[0]))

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
		"\nPackage page: " + siteURL + full + "\n" +
		"\nTo work on it, run rtly fetch after cloning, then rtly test (or plainly bazel test //...) on x86-64 Linux.\n"

	err = writeFiles(dir, files)
	if err != nil {
		return err
	}

	putNew(deps, dir, full, "package")

	opts := newOptions(dir, full, licence)

	_, err = initman.Write(ctx, dir, opts)
	if err != nil {
		return err //nolint:wrapcheck // worded by initman
	}

	sayWhatWorksHere(deps)
	say.Printf(
		deps.stdout,
		"Created %s with MODULE.bazel, BUILD.bazel, %s, src/lib.rt, proofs/Lib.antt, "+
			".bazelrc, .bazelignore, .bazelversion, .gitignore and rattlery.json.\n",
		dir, listed,
	)
	say.Printf(deps.stdout, "%s\n", bazelNote)

	shareNewCache(ctx, deps, dir)

	err = setUpCompiler(ctx, deps, dir)
	if err != nil {
		return err
	}

	printNewNext(deps, opts.Toolchain, dir, full, licence)

	return nil
}

func sayLowered(deps env, typed, lower string) {
	if typed != lower {
		warn(deps, []string{loweredNote(typed, lower)})
	}
}

func putNew(deps env, folder, name, kind string) {
	deps.put("folder", folder)
	deps.put("name", name)
	deps.put("kind", kind)
}

func errBinName(typed string) error {
	return usageError(fmt.Sprintf(
		"%q has a slash. %s makes a program of your own, which takes a plain name such as myapp. "+
			"To publish it, push it to GitHub and run rtly init in it",
		typed, flagBin,
	))
}

// Rattle takes no dash in a crate name.
func crateName(name string) string { return strings.ReplaceAll(name, "-", "_") }

func nameFault(name string) string {
	switch {
	case appName.MatchString(name):
		return ""
	case name == "":
		return "it is empty"
	case strings.ContainsAny(name, " \t"):
		return "it has a space"
	case name[0] >= '0' && name[0] <= '9':
		return "it starts with a digit"
	case strings.Trim(name, "-_") != name:
		return "it starts or ends with - or _"
	default:
		return "only letters a to z, digits, - and _ fit"
	}
}

func warnInsideProject(deps env, name string) {
	here, err := os.Getwd()
	if err != nil {
		return
	}

	outer, err := core.Workspace(here)
	if err == nil {
		warn(deps, []string{name + " is inside the project in " + outer +
			". It is a project of its own, so use rtly run inside " + name})
	}
}

func newFiles(name string) map[string]string {
	return map[string]string{
		moduleFile:        strings.Replace(newModule, "%s", name, 1),
		buildFile:         strings.ReplaceAll(newBuild, "%s", crateName(name)),
		"src/lib.rt":      newLib,
		"proofs/Lib.antt": newProofs,
		".gitignore":      bazel.GitIgnore,
		bazel.IgnoreFile:  filepath.Dir(packagesDir) + "\n",
		".bazelversion":   claims.BazelVersion + "\n",
		bazelRC:           bazel.TestOutput,
		"README.md":       "# " + name + "\n\n" + newDescription + "\n",
	}
}

// newApp makes a project that uses packages and is not meant to be published.
func newApp(ctx context.Context, deps env, args []string, typed, licence string) error {
	name := strings.ToLower(typed)
	sayLowered(deps, typed, name)

	if fault := nameFault(name); fault != "" {
		return usageError(fmt.Sprintf("%q cannot name a project: %s. Try a name such as myapp",
			typed, fault))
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

	source, program := srcLib, slices.Contains(args, flagBin)
	if program {
		delete(files, source)
		source = srcMain
		files[source] = newMain
		files["BUILD.bazel"] = strings.ReplaceAll(newBinBuild, "%s", crateName(name))
	}

	listed := addAppAgents(files, args, name, source)

	err = writeFiles(name, files)
	if err != nil {
		return err
	}

	kind := "project"
	if program {
		kind = "program"
	}

	putNew(deps, name, name, kind)

	sayWhatWorksHere(deps)
	say.Printf(
		deps.stdout,
		"Created %s with MODULE.bazel, BUILD.bazel, %s, proofs/Lib.antt, "+
			".bazelrc, .bazelignore, .bazelversion and .gitignore.\n",
		name, listed,
	)
	say.Printf(deps.stdout, "%s\n", bazelNote)

	shareNewCache(ctx, deps, name)

	return finishApp(ctx, deps, name, args)
}

func finishApp(ctx context.Context, deps env, name string, args []string) error {
	err := setUpCompiler(ctx, deps, name)
	if err != nil {
		return err
	}

	if slices.Contains(args, flagBin) {
		warnInsideProject(deps, name)
		sayProgramSteps(deps, name)

		return nil
	}

	const addOne = "rtly add github.com/rattlery/json"

	if deps.canPublish {
		sayNewSteps(deps, name, addOne, "rtly test")
	} else {
		say.Printf(deps.stdout, "Next:\n  cd %s\n  %s\n", name, addOne)
	}

	return nil
}

func addAppAgents(files map[string]string, args []string, name, source string) string {
	if slices.Contains(args, flagNoAgents) {
		return source
	}

	template := newAppAgents
	if source == srcMain {
		template = newProgramAgents
	}

	text := strings.Replace(template, "%s", name, 1)
	files[agentsFile] = strings.Replace(text, srcLib, source, 1)

	return source + ", " + agentsFile
}

func sayProgramSteps(deps env, name string) {
	if !deps.canPublish {
		say.Printf(
			deps.stdout,
			"Running a program also needs AVX2. "+
				"Here you can edit %s and add packages with rtly add in %s.\n",
			filepath.Join(name, "src", "main.rt"), name,
		)

		return
	}

	err := claims.MissingBuildTools(lookBuildTool)
	if err != nil {
		say.Printf(deps.stdout, "Before building: %v.\n", err)
	}

	linkNew(deps, name)
	say.Printf(deps.stdout, "Next:\n  cd %s\n  rtly run\n  rtly test\n", name)

	if !standardKept() {
		sayLongBuild(deps.stdout)
		sayOfferStd(deps.stdout, name)
	}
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
	info, err := os.Lstat(dir)
	if err == nil && !info.IsDir() {
		return refuse(dir + " is a link or a file, not a folder")
	}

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
		return "", usageError(pack.RefusedFlag(flagLicense, code).Error())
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

	files[agentsFile] = strings.Replace(newAgents, "%s", name, 1)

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
